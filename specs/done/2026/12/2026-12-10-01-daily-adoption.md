# Daily adoption: new, returning, gone, by value

## Why

`stats/daily` only counted the installs seen each day. It could not say whether
a day's installs were new or the same ones as before, how many stopped pinging,
or how versions spread over time.

## What

`GET /v1/{project}/stats/daily` adds to each day:

- `new`: installs whose first ping ever is that day; `returning` = `installs - new`.
- `gone`: installs whose latest ping is that day, given only for days at least 7
  days old.
- `values`, when `by=<dotted path>` is given: the installs of that day by the value
  at that path (strings, numbers and booleans only), 50 values at most per day,
  the rest under `(other)`.

The server still knows no payload field: `new` and `gone` use the envelope
(`installUid`, the day), and `by` is a path chosen by the caller. A path is 1 to
6 keys of letters, digits, `_` and `-`; anything else is a `400`.
