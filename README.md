# goldrecon

A command-line tool that batch-reconciles gold **trade-in** (以旧换新) and
**gold-bar sale** (金条销售) ledgers exported by stores and bank channels.

For every transaction it recomputes the payable from the configured daily gold
price windows, loss (depreciation) rates, per-gram work fees and tax rates, then
compares the recomputed amount against the amount the store recorded. It writes
a **reconciliation statement** and an **exception list**, and uses a stable
exit code so it can be wired into batch schedulers.

## Why

Manual settlement of large daily batches is slow and error-prone: old-gold
weighing, loss conversion, same-day price differences, work fees and the current
tax rules all interact. `goldrecon` does the arithmetic deterministically in
fixed point, flags problematic vouchers instead of dropping them, and never
double-counts a settled order — even when the same batch is re-run or resumed
after a crash.

## Install / build

```bash
go build -o goldrecon ./cmd/goldrecon
```

Requires Go 1.26.

## Commands

```
goldrecon run            Settle a ledger, persist progress, write reports.
goldrecon report         Rebuild the report from ledger + state (read-only).
goldrecon config-check   Validate a configuration file.
goldrecon help           Show usage.
```

### Common flags

| Flag | Meaning |
| --- | --- |
| `-i, --input FILE` | Ledger TSV file, or `-` / omitted for **stdin** |
| `-c, --config FILE` | Configuration JSON (required) |
| `-s, --state FILE` | State file for idempotency/resume (default `state.json`) |
| `-o, --out DIR` | Output directory (default `out`) |
| `--concurrency N` | Parallel settlement workers (default 1) |
| `--reset` | Discard persisted state before running |

### Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Processed, no exceptions |
| `1` | Processed, exceptions present (data quality / deferred / duplicates) |
| `2` | Cannot process (bad config, unreadable input) or interrupted |

## Input

A **tab-separated** ledger with a header row. Columns may appear in any order;
extra columns are ignored. Required columns:

```
order_no date type grade tax_category recorded_amount
```

Optional columns: `store_id channel old_weight new_weight bar_weight
unit_price work_fee_rate loss_rate price_lock_date`.

- `type` is `tradein` or `bar`.
- `tradein` requires `old_weight > 0` and `new_weight > 0`; `bar` requires
  `bar_weight > 0`.
- `unit_price`, `work_fee_rate` and `loss_rate` override the config when
  non-zero; otherwise the config defaults apply.
- `price_lock_date` is the date the price was locked. If it differs from
  `date`, a `PRICE_LOCK_CONFLICT` is raised (and the locked date's price is
  used for settlement).

Malformed lines are **never silently dropped**: they appear in the exception
list as `PARSE_ERROR` with the line number, offending field and reason.

See `examples/transactions.tsv` for a worked sample.

## Configuration

JSON (see `examples/config.json`):

```json
{
  "prices": { "2026-08-17": { "AU999": { "open":"750.00","close":"751.00","min":"748.00","max":"754.00" } } },
  "loss_rates":     { "AU999": "0.005" },
  "work_fee":       { "AU999": "12.00" },
  "tax_rates":      { "standard": "0.13", "reduced": "0.09", "exempt": "0" },
  "default_tax":    "standard",
  "price_tolerance": "0.50",
  "amount_tolerance": "0.01"
}
```

`close` is the price used for settlement when a record carries no `unit_price`;
`min`/`max` bound the allowed intraday fluctuation window.

## Output

Written to `--out` (default `out`):

- `reconciliation.json` — full per-line statement and totals.
- `exceptions.json` — the exception list.
- `summary.txt` — human-readable summary (also printed to stdout by `run`).

### Exception codes

| Code | Meaning |
| --- | --- |
| `WEIGHT_MISMATCH` | Recomputed amount differs from recorded beyond tolerance |
| `DUPLICATE_ORDER` | Order number appears more than once |
| `PRICE_OUT_OF_BOUNDS` | Recorded unit price outside the day's window |
| `PRICE_LOCK_CONFLICT` | Price lock date differs from transaction date |
| `MISSING_PRICE` / `UNKNOWN_GRADE` / `UNKNOWN_TAX` | Missing configuration (deferred, retried next run) |
| `PARSE_ERROR` | Malformed ledger line |

## Idempotency & resume

`run` persists every settled order to the state file. Re-running the same batch
settles nothing new (orders are reported as `skipped`) and never double-counts.
If a run is interrupted (Ctrl-C / SIGTERM), the committed progress is flushed and
a later `run` resumes automatically. Orders blocked by missing configuration are
**not** committed, so fixing the config and re-running retries them.

## Examples

```bash
# Validate config
./goldrecon config-check -c examples/config.json

# Settle the sample ledger
./goldrecon run -i examples/transactions.tsv -c examples/config.json \
    -s /tmp/state.json -o /tmp/out
echo "exit: $?"        # 0 clean, 1 has exceptions, 2 fatal/interrupted

# Read from stdin
cat examples/transactions.tsv | ./goldrecon run -c examples/config.json \
    -s /tmp/state.json -o /tmp/out

# Re-run: idempotent (orders show as skipped)
./goldrecon run -i examples/transactions.tsv -c examples/config.json \
    -s /tmp/state.json -o /tmp/out
```

## Docker

The image is multi-stage, statically linked, and supports `amd64` and `arm64`.
No ports are exposed (CLI only).

```bash
# Build for the host platform
docker build -t goldrecon .

# Cross-build for both platforms
docker buildx build --platform linux/amd64,linux/arm64 -t goldrecon:multi .

# Run: mount config + ledger, write reports to a mounted output dir
docker run --rm \
    -v "$PWD/examples:/work" \
    -v "$PWD/out:/out" \
    goldrecon run -i /work/transactions.tsv -c /work/config.json \
        -s /out/state.json -o /out
echo "exit: $?"
```

## Testing

```bash
go test -timeout=120s -count=1 ./...
```

Tests cover the normal path, every exception type, idempotent re-runs,
resume-after-interrupt, concurrent settlement, and read-only reporting. No
external services are required.

## Project layout

```
cmd/goldrecon/   CLI entry point (run / report / config-check)
internal/
  fixed/         6-decimal fixed-point type (weight, price, money)
  config/        configuration loading + validation
  record/        TSV ledger parser (no silent drops)
  calc/          settlement arithmetic (trade-in & bar)
  model/         shared reporting types (breaks the state/recon cycle)
  state/         idempotency store (atomic, concurrent-safe, resumable)
  recon/         orchestration + exception detection + report writer
examples/       sample config and ledger
```
