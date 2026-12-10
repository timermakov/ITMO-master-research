package main

import (
	"context"
	"fmt"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
)

func main() {
	src := clientroute.NewZKSource([]string{"127.0.0.1:2181"}, "loaded-service", 10*time.Second, func(ok bool) {
		fmt.Println("zk connected:", ok)
	})
	hostPorts := map[string]string{
		"loaded-service-active:8080": "127.0.0.1:8080",
		"loaded-service-warmup:8081": "127.0.0.1:8081",
	}
	c, err := clientroute.NewClient(context.Background(), clientroute.Config{
		ClientID:    "smoke",
		ResolveAddr: func(addr string) string { return hostPorts[addr] },
	}, src)
	if err != nil {
		panic(err)
	}
	defer func() { _ = c.Close() }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(c.Instances()) == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Println("instances:", c.Instances())
	fmt.Println("mirror:", c.MirrorConfig())

	for i := 0; i < 5; i++ {
		status, lat, err := c.Do(context.Background(), "/work?seed=42&samples=20000")
		fmt.Printf("do %d: status=%d latency=%v err=%v\n", i, status, lat, err)
	}
	time.Sleep(500 * time.Millisecond)
}
