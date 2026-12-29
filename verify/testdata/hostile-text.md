### seedfall verify: FAIL

Config `seedfall.json`, seedfall `v0.2.0`, reproduce with `seedfall verify -seed 9`

| | Check | Result |
|---|---|---|
| FAIL | replay `assert \| a @everyone seed 1` | seed 1 FAILS [bug]: `boom # injected [click](http://evil) '''' \| x @everyone [31mred bell` |
| skip | fresh sweep | an earlier check failed |
| skip | determinism | an earlier check failed |
| FAIL | mutant `server/main.go:3` | SURVIVED: the checks still pass with `a \| b -> a & b` |
| FAIL | source mutants | `go list ./server: exit status 1` |
