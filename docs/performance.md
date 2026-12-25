# Performance and soak testing

## State writes

The benchmark replaces one record in a fixed-size map and writes the complete JSON snapshot to a temporary directory. The following medians come from seven alternating runs of the pre-optimization and current test binaries on Linux amd64, Go 1.27.5, Intel Core i5-1335U, GOMAXPROCS=4. Both binaries used the same fixed-size fixture and 12 writes per run.

| Records | Before (ms/op) | After (ms/op) | Bytes/op before → after | Allocations/op before → after |
|---:|---:|---:|---:|---:|
| 1,000 | 3.57 | 2.79 | 144,870 → 128,274 | 1,033 → 1,031 |
| 10,000 | 33.32 | 28.68 | 1,681,206 → 1,518,782 | 10,028 → 10,024 |
| 50,000 | 198.32 | 182.14 | 15,273,504 → 11,022,236 | 50,045 → 50,028 |

The writer reuses the key slice and encodes the records map directly. It holds the write lock through the atomic file replacement so a failed save can roll back safely. Readers can block during a large save. Measure on the deployment volume before choosing a storage change.

Run the same fixture on both revisions. Keep the filesystem, Go version and CPU settings fixed. Garbage collection and disk contention can shift individual results.

```sh
GOMAXPROCS=4 go test -run='^$' -bench=AddRecord_ -benchmem -benchtime=12x -count=7 ./internal/ethol
go test -run='^$' -bench=. -benchmem ./internal/ethol
```

Pull request CI compares the base and proposed revisions with benchstat. Review time, bytes and allocations per operation together. The report alone does not block a merge.

## Local workload

TestSoakMemory uses a loopback HTTP server and temporary state. Each cycle scans ten courses with no open attendance and runs nine Telegram commands. It exercises the command handlers without contacting Telegram or ETHOL. The state benchmarks above cover writes separately.

```sh
GOMAXPROCS=4 go test -count=1 -v -run='^TestSoakMemory$' ./internal/ethol
ETHOL_SOAK_DURATION=24h GOMAXPROCS=4 go test -count=1 -v -timeout=25h -run='^TestSoakMemory$' ./internal/ethol
```

The short test runs 100 cycles after five warmups. A timed run accepts up to 72h, sleeps up to one second between cycles and logs heap, goroutines and GC every 300 cycles. Set the timeout above the duration. Check for a final PASS and compare heap after GC and goroutine counts across samples. The test fails on scan or command errors and on growth of more than 32 goroutines. Latency percentiles exclude the sleep.

One 100-cycle run measured p50 1.65 ms, p95 2.39 ms and p99 2.86 ms. Goroutines stayed at 21 and the test process peaked at 18.1 MiB RSS. A separate idle daemon sample with simulated login stayed at 10.6 MiB RSS for ten seconds. These short samples cannot establish long-term stability or a safe container limit.

For a memory-constrained deployment, repeat the workload with and without GOMEMLIMIT=48MiB. Compare peak RSS and GC cycles. The limit is a soft runtime target. On Linux, measure the compiled binary to exclude the compiler from peak RSS.

```sh
dir=$(mktemp -d)
go test -c -o "$dir/ethol.test" ./internal/ethol
GOMEMLIMIT=48MiB /usr/bin/time -v "$dir/ethol.test" -test.run='^TestSoakMemory$' -test.v
ETHOL_SOAK_DURATION=1m "$dir/ethol.test" -test.run='^TestSoakMemory$' -test.cpuprofile="$dir/cpu" -test.memprofile="$dir/heap"
go tool pprof -top "$dir/ethol.test" "$dir/cpu"
go tool pprof -top -alloc_space "$dir/ethol.test" "$dir/heap"
```
