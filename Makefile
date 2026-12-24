.PHONY: test vet lint build tidy profile-cpu profile-flame profile-heap load compose-up compose-down bench-s0 bench-s-ref bench-s-dw bench-overhead bench-h4 bench-all figures results-v4 l1-mvp l1-analysis group-run group-analysis

ifneq (,$(wildcard .env.local))
include .env.local
export
endif

GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint
L1_RESULTS ?= results/l1-mvp
L1_TRACE ?= benchmark/traces/l1-mvp-100.json
GROUP_CONFIG ?= results/group-warmup/run.json
GROUP_RESULTS ?= results/group-warmup

test:
	cd clientroute && go test ./...
	cd warmkit && go test ./...
	cd internal/envcfg && go test ./...
	cd internal/pprofserver && go test ./...
	cd LoadedService && go test ./...
	cd cmd/mirror-proxy && go test ./...
	cd cmd/warmup-coordinator && go test ./...
	cd benchmark && go test ./...
	bash -n benchmark/scripts/run_v4.sh
	bash -n benchmark/scripts/run_v4_extra.sh
	bash -n benchmark/scripts/run_l1_mvp.sh
	python -m unittest discover -s benchmark/scripts -p 'test_*.py'

vet:
	cd clientroute && go vet ./...
	cd warmkit && go vet ./...
	cd internal/envcfg && go vet ./...
	cd internal/pprofserver && go vet ./...
	cd LoadedService && go vet ./...
	cd cmd/mirror-proxy && go vet ./...
	cd cmd/warmup-coordinator && go vet ./...
	cd benchmark && go vet ./...

lint:
	cd clientroute && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd warmkit && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd internal/envcfg && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd internal/pprofserver && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd LoadedService && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd cmd/mirror-proxy && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd cmd/warmup-coordinator && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...
	cd benchmark && GOLANGCI_LINT_CACHE="$(GOLANGCI_LINT_CACHE)" golangci-lint run ./...

build:
	cd LoadedService && go build -o ../bin/loadedservice ./cmd/server
	cd cmd/mirror-proxy && go build -o ../../bin/mirror-proxy .
	cd cmd/warmup-coordinator && go build -o ../../bin/warmup-coordinator .
	cd benchmark && go build -o ../bin/bench ./cmd/bench
	cd benchmark && go build -o ../bin/l1bench ./cmd/l1bench
	cd LoadedService && go build -o ../bin/group-warmup-node ./cmd/group-warmup-node
	cd benchmark && go build -o ../bin/group-warmup-bench ./cmd/group-warmup-bench

results-v4:
	python benchmark/scripts/analyze_v4.py results/v4
	python benchmark/scripts/conclusions_v4.py results/v4/analysis
	python benchmark/scripts/validate_v4.py results/v4
	python benchmark/scripts/audit_series.py results/v4/steady results/v4/analysis/audit-steady.json
	if [ -d results/v4/warmup-steps ]; then python benchmark/scripts/audit_series.py results/v4/warmup-steps results/v4/analysis/audit-warmup-steps.json; fi
	if [ -d results/v4/capacity ]; then python benchmark/scripts/audit_series.py results/v4/capacity results/v4/analysis/audit-capacity.json; fi
	python benchmark/scripts/verify_hashes.py results/v4
	python benchmark/scripts/figures_v4.py results/v4

tidy:
	go work sync
	cd warmkit && go mod tidy
	cd internal/envcfg && go mod tidy
	cd internal/pprofserver && go mod tidy
	cd LoadedService && go mod tidy
	cd cmd/mirror-proxy && go mod tidy
	cd cmd/warmup-coordinator && go mod tidy
	cd benchmark && go mod tidy

profile-cpu:
	@test -n "$(DWSS_PPROF_HTTP_ADDR)" || (echo "DWSS_PPROF_HTTP_ADDR required in .env.local" && exit 1)
	@test -n "$(DWSS_PPROF_PROFILE_SECONDS)" || (echo "DWSS_PPROF_PROFILE_SECONDS required" && exit 1)
	mkdir -p results
	go tool pprof -raw -output=results/cpu.txt \
		"http://$(DWSS_PPROF_HTTP_ADDR)/debug/pprof/profile?seconds=$(DWSS_PPROF_PROFILE_SECONDS)"

profile-flame:
	@test -n "$(DWSS_PPROF_HTTP_ADDR)" || (echo "DWSS_PPROF_HTTP_ADDR required in .env.local" && exit 1)
	@test -n "$(DWSS_PPROF_PROFILE_SECONDS)" || (echo "DWSS_PPROF_PROFILE_SECONDS required" && exit 1)
	@test -n "$(DWSS_PPROF_UI_ADDR)" || (echo "DWSS_PPROF_UI_ADDR required" && exit 1)
	go tool pprof -http=$(DWSS_PPROF_UI_ADDR) \
		"http://$(DWSS_PPROF_HTTP_ADDR)/debug/pprof/profile?seconds=$(DWSS_PPROF_PROFILE_SECONDS)"

profile-heap:
	@test -n "$(DWSS_PPROF_HTTP_ADDR)" || (echo "DWSS_PPROF_HTTP_ADDR required in .env.local" && exit 1)
	mkdir -p results
	go tool pprof -raw -output=results/heap.txt \
		"http://$(DWSS_PPROF_HTTP_ADDR)/debug/pprof/heap"

compose-up:
	docker compose -f deploy/docker-compose.yml --env-file .env.local up --build

compose-down:
	docker compose -f deploy/docker-compose.yml --env-file .env.local down

bench-s0:
	cd benchmark && go run ./cmd/bench run --scenarios s0-control --out ../results/s0

bench-s-ref:
	cd benchmark && go run ./cmd/bench run --scenarios s-ref --out ../results/s-ref

bench-s-dw:
	cd benchmark && go run ./cmd/bench run --scenarios s-dw --out ../results/s-dw

bench-overhead:
	cd benchmark && go run ./cmd/bench run --scenarios overhead --out ../results/overhead

bench-all:
	cd benchmark && go run ./cmd/bench run --scenarios all --interleave --out ../results/full

figures:
	python -m pip install -q -r scripts/benchmark-figures/requirements.txt
	python scripts/benchmark-figures/generate_all.py --out figures

l1-mvp:
	bash benchmark/scripts/run_l1_mvp.sh

l1-analysis:
	python benchmark/scripts/analyze_l1_mvp.py $(L1_RESULTS) --trace $(L1_TRACE) --figures

group-run:
	cd benchmark && go run ./cmd/group-warmup-bench --config ../$(GROUP_CONFIG)

group-analysis:
	python benchmark/scripts/analyze_group_warmup.py $(GROUP_RESULTS)
	python benchmark/scripts/figures_group_warmup.py $(GROUP_RESULTS)
