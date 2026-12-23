package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

type processWorker struct {
	cmd    *exec.Cmd
	output string
	done   chan error
	log    *os.File
}

type workerResults struct {
	Results []vegeta.Result `json:"results"`
}

func writeWorkerResults(path string, results []vegeta.Result) error {
	data, err := json.Marshal(workerResults{Results: results})
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func readWorkerResults(path string) ([]vegeta.Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var payload workerResults
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	return payload.Results, nil
}

func waitForPath(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func startProcessAttacks(mode, baseURL string, rps, clients int, timeout time.Duration, zk, service string, activeURLs, activeIDs []string, warmupURL string, startSignal <-chan struct{}, tracePath, out string) (func(), []func(), <-chan []vegeta.Result, error) {
	if clients < 1 {
		return nil, nil, nil, fmt.Errorf("clients must be positive")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, nil, err
	}
	workerProcs := os.Getenv("DWSS_L1_WORKER_GOMAXPROCS")
	if workerProcs == "" {
		return nil, nil, nil, fmt.Errorf("DWSS_L1_WORKER_GOMAXPROCS is required with independent clients")
	}
	dir := filepath.Dir(out)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, nil, err
	}
	prefix := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out))
	startFile := filepath.Join(dir, prefix+".workers-start")
	stopFile := filepath.Join(dir, prefix+".workers-stop")
	_ = os.Remove(startFile)
	_ = os.Remove(stopFile)
	rates := distributeRate(clients, rps)
	workers := make([]*processWorker, 0, clients)
	cleanup := func() {
		_ = os.WriteFile(stopFile, []byte("stop\n"), 0o644)
		for _, worker := range workers {
			if worker.cmd.ProcessState == nil {
				_ = worker.cmd.Process.Kill()
			}
			_ = worker.log.Close()
		}
	}
	for index, rate := range rates {
		output := filepath.Join(dir, fmt.Sprintf("%s.worker-%d.json", prefix, index+1))
		readyFile := filepath.Join(dir, fmt.Sprintf("%s.worker-%d.ready", prefix, index+1))
		_ = os.Remove(readyFile)
		logPath := filepath.Join(dir, fmt.Sprintf("%s.worker-%d.log", prefix, index+1))
		logFile, err := os.Create(logPath)
		if err != nil {
			cleanup()
			return nil, nil, nil, err
		}
		args := []string{
			"-worker", "-mode", mode, "-worker-target", baseURL,
			"-trace", tracePath, "-out", output,
			"-rps", strconv.Itoa(rate), "-clients", "1", "-timeout", timeout.String(),
			"-zk", zk, "-service", service,
			"-active", strings.Join(activeURLs, ","), "-active-ids", strings.Join(activeIDs, ","), "-warmup", warmupURL,
			"-ready-file", readyFile, "-start-file", startFile, "-stop-file", stopFile,
		}
		cmd := exec.Command(executable, args...)
		cmd.Env = os.Environ()
		foundProcs := false
		for envIndex, value := range cmd.Env {
			if strings.HasPrefix(value, "GOMAXPROCS=") {
				cmd.Env[envIndex] = "GOMAXPROCS=" + workerProcs
				foundProcs = true
			}
		}
		if !foundProcs {
			cmd.Env = append(cmd.Env, "GOMAXPROCS="+workerProcs)
		}
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		worker := &processWorker{cmd: cmd, output: output, done: make(chan error, 1), log: logFile}
		if err := cmd.Start(); err != nil {
			_ = logFile.Close()
			cleanup()
			return nil, nil, nil, err
		}
		workers = append(workers, worker)
		go func() { worker.done <- cmd.Wait() }()
	}
	for _, worker := range workers {
		readyFile := strings.TrimSuffix(worker.output, ".json") + ".ready"
		if err := waitForPath(readyFile, timeout+10*time.Second); err != nil {
			cleanup()
			return nil, nil, nil, fmt.Errorf("worker %s: %w", worker.output, err)
		}
	}
	go func() {
		<-startSignal
		_ = os.WriteFile(startFile, []byte("start\n"), 0o644)
	}()
	stop := func() { _ = os.WriteFile(stopFile, []byte("stop\n"), 0o644) }
	collected := make(chan []vegeta.Result, 1)
	go func() {
		var results []vegeta.Result
		for _, worker := range workers {
			if err := <-worker.done; err != nil {
				fmt.Fprintf(os.Stderr, "worker %s: %v\n", worker.output, err)
			}
			data, err := readWorkerResults(worker.output)
			if err != nil {
				fmt.Fprintf(os.Stderr, "worker results %s: %v\n", worker.output, err)
				continue
			}
			results = append(results, data...)
		}
		for _, worker := range workers {
			_ = worker.log.Close()
		}
		collected <- results
	}()
	return stop, []func(){cleanup}, collected, nil
}

func runWorker(mode, target, tracePath, out string, rps int, timeout time.Duration, zk, service string, activeURLs, activeIDs []string, warmupURL, readyFile, startFile, stopFile string) error {
	traceBytes, err := os.ReadFile(tracePath)
	if err != nil {
		return err
	}
	var trace traceFile
	if err := json.Unmarshal(traceBytes, &trace); err != nil {
		return err
	}
	startSignal := make(chan struct{})
	stop, closers, results, err := startAttacks(mode, target, trace.ClientIDs, rps, 1, timeout, zk, service, activeURLs, activeIDs, warmupURL, startSignal, false, tracePath, out)
	if err != nil {
		return err
	}
	defer func() {
		for _, closeClient := range closers {
			closeClient()
		}
	}()
	if err := os.WriteFile(readyFile, []byte("ready\n"), 0o644); err != nil {
		return err
	}
	if err := waitForPath(startFile, timeout+30*time.Second); err != nil {
		stop()
		return err
	}
	close(startSignal)
	if err := waitForPath(stopFile, 24*time.Hour); err != nil {
		stop()
		return err
	}
	stop()
	all := <-results
	for _, closeClient := range closers {
		closeClient()
	}
	closers = nil
	return writeWorkerResults(out, all)
}
