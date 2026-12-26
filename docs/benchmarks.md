# Reproduction and measurements

Run `sh scripts/measure.sh ../baseline` from the Go checkout with a disposable copy of the pinned Python reference. The Python harness selects parser definitions from the AST and blocks socket activity. The timing samples predate PR 43, which did not change the parsers. Run serially on Linux amd64 with one Go scheduler thread. The shared host reported nine CPUs and 9.7 GiB RAM. No dedicated quota or Render measurement was available.

[Python raw](python.txt) has run number, wall nanoseconds, CPU nanoseconds, maximum RSS in KiB. [Go raw](go.txt) includes wall nanoseconds and drain durations. Run zero warms each parser. Both hashes match for 792 styled captions. Five subsequent wall-time medians were 35.102 ms on Python 3.12.16 and 10.415 ms on Go 1.27.5, a 70.3% reduction for this fixture. Python production targets 3.15.3. Scheduling noise, interpreter differences and the narrow fixture preclude production conclusions.

TestDrain used zero-latency in-memory fakes. Each task has 12 episodes at three qualities, two processing targets, one helper and one final target. One, two and 22 tasks yielded 145, 290 and 3,190 unique successful operations. The large case checked 1,584 change keys before 792 helper operations, 792 final sends and 22 pins. No confirmed duplicate or missing processing key. Retries use virtual time. Separate TestJournal and TestMongo use loopback MongoDB 7.0.24.

No matched end-to-end Python trace, network simulation, webhook latency distribution, cold start, Go CPU or RSS series, bandwidth or Render memory proof yet. The synthetic operation model cannot establish real helper fidelity.
