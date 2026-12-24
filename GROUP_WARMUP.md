# Групповое распространение информации

Эксперимент сравнивает `singlecast`, `multicast`, `broadcast/flooding`, `gossip push` и `gossip push-pull` на отдельных Go-процессах. Каждый узел имеет собственный HTTP-сервер, PID, рабочий набор и время получения информации. Загрузка связана с ВКР: узел строит 100 записей через `ReportStore` и подтверждает готовность контрольным cache hit.

## Сборка

```bash
make build
GOOS=linux GOARCH=amd64 go build -o bin/group-warmup-node-linux-amd64 ./LoadedService/cmd/group-warmup-node
GOOS=linux GOARCH=amd64 go build -o bin/group-warmup-bench-linux-amd64 ./benchmark/cmd/group-warmup-bench
```

## Локальный smoke

```bash
python benchmark/scripts/run_group_warmup_study.py \
  --bench bin/group-warmup-bench.exe \
  --node-binary bin/group-warmup-node.exe \
  --out results/group-smoke \
  --nodes 10 --reps 1 --loss 0 --failures 0 --base-port 15000
```

Расширенный smoke:

```bash
python benchmark/scripts/run_group_warmup_study.py \
  --bench bin/group-warmup-bench.exe \
  --node-binary bin/group-warmup-node.exe \
  --out results/group-advanced-smoke \
  --nodes 10 --algorithms broadcast,gossip-push \
  --loss 10 --loss-model burst --burst-length 2 \
  --failures 2 --failure-at-percent 50 \
  --topology ring --latency-ms 2 --latency-jitter-ms 1 \
  --run-timeout-ms 5000 --base-port 16000
```

## Облачные серии

Переменные окружения задаются только локально и не коммитятся:

```bash
export VKCLOUD_SSH_TARGET='user@host'
export VKCLOUD_SSH_KEY='/path/to/private-key'
```

Базовые серии:

```bash
bash benchmark/scripts/run_group_warmup_remote.sh \
  --nodes 100 --reps 30 --loss 0 --failures 0 \
  --base-port 15000 --run-timeout-ms 3000 --startup-timeout-ms 20000
```

Расширенные серии:

```bash
ADV_REPS=10 ATTEMPT_REPS=30 bash benchmark/scripts/run_group_warmup_advanced.sh
```

Серия включает:

- `attempts = 1, 2, 4, 8` при 20 % потерь;
- масштабирование 100, 200 и 500 процессов;
- `fanout = 1, 2, 4` и интервалы gossip 10, 25, 50, 100 мс;
- `ring`, `grid` и случайную связную топологию;
- независимые и burst-потери;
- отказы до старта и при 50 % получивших информацию;
- базовую задержку 0, 5 и 20 мс с джиттером.

## Анализ

```bash
python benchmark/scripts/analyze_group_warmup.py results/group-cloud
python benchmark/scripts/figures_group_warmup.py results/group-cloud --nodes 100
python benchmark/scripts/analyze_group_warmup_advanced.py results/group-advanced
python benchmark/scripts/figures_group_warmup_advanced.py results/group-advanced
```

Каждый прогон сохраняет `run.json`, `cluster.json`, `result.json`, `nodes.log` и `resources.jsonl`. Анализ повторно читает только эти файлы. Проверки находятся в `analysis/validation.json`.

## Метрики и границы

- `receivedAt`: первое получение информации узлом.
- `readyAt`: завершение рабочего набора из 100 записей.
- P50, P95 и P99 рассчитываются по узлам внутри прогона. Bootstrap 95 % CI рассчитывается по независимым повторам.
- `multicast` является групповой рассылкой на прикладном уровне по HTTP, а не IP multicast.
- Потери вводятся приложением. Физическая потеря пакетов сетевой картой не измеряется.
- Все процессы работают на одной ВМ. Это не отдельные физические узлы.
- ZooKeeper и боевой mirror-трафик не входят в измеряемый путь.

## Проверки

```bash
make vet
make test
make build
bash -n benchmark/scripts/run_group_warmup_advanced.sh
```
