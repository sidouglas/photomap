# Viewer e2e tests

Headless browser tests for the web viewer (`web/app.js`), using
[Playwright](https://playwright.dev). They cover the interaction and network-failure
behaviour that the Go unit tests can't reach.

## Running

From the repo root (needs Go and Node):

```sh
make e2e
```

That installs the npm deps and Chromium, then runs the suite. You only need the
install once. After that, run from this directory for a faster loop:

```sh
npx playwright test                              # whole suite
npx playwright test tests/interactions.spec.js   # one file
npx playwright test -g "geo picker"              # tests whose name matches
npx playwright test --headed                     # watch it in a visible browser
npx playwright test --ui                         # interactive runner
npx playwright test --debug -g "album"           # step through one test
```

When a test fails, its trace (screenshots, DOM, and network for each step) is
kept under `test-results/`:

```sh
npx playwright show-trace test-results/<test-folder>/trace.zip
```

## How it works

- `global-setup.js` builds the binary into `.bin/` once per run, so tests always
  pick up your latest Go and `web/` changes.
- `fixtures.js` gives each test its own server: a temp copy of `library/` and a
  throwaway cache, on an ephemeral port (`-addr 127.0.0.1:0`). It scans, then
  hands the test the item ids (`ids.london`, `ids.paris`, `ids.tokyo`). Nothing
  touches `./data` or a real library.
- `library/` holds three small placeholder photos. London and Paris carry GPS;
  Tokyo doesn't. In the timeline they sort Tokyo, Paris, London.
- Map tile requests are blocked. Any uncaught page error or unhandled rejection
  fails the test.
- `failNext(page, method, url, "abort" | "500")` makes the next matching request
  fail (a dropped connection or an HTTP 500) and returns a function that lifts it.

## Tests

- `tests/network-failures.spec.js`: every mutation (set/clear location, add/remove
  tag, album delete/remove item), against both failure modes. Each test checks
  for user feedback, a usable UI, and recovery once the network returns.
- `tests/interactions.spec.js`: Located-only membership after a geotag change,
  the geo picker keyboard flow, and tag add/remove races.

CI runs the suite on every push to `main` and on every PR (`.github/workflows/ci.yml`).
