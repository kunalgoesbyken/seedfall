### seedfall verify: FAIL

Config `seedfall.json`, seedfall `v0.2.0`, reproduce with `seedfall verify -seed 9`

| | Check | Result |
|---|---|---|
| pass | replay `seed 9` | passes, twice, with identical host calls and traces |
| FAIL | fresh sweep, seeds 10-12 | 3 of 3 seeds pass, but 2 properties were never reached or never true: `never runs`, `ping @org/team \| now` |
| skip | determinism | an earlier check failed |
