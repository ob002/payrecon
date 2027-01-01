# payrecon

Finds missing, duplicate and mismatched payments after a billing outage, **before** rescheduled autopays run.

When online payments go down, some residents pay by check while their autopay is still waiting. Restart the autopays blindly and those residents are charged twice. `payrecon` compares three exports and lists every item that needs a person. It only reads files: it never moves money, changes a record or connects to a network.

All data in this repository is made up.

## Try it

Needs Go 1.22 or newer. No other dependencies.

```bash
go run ./cmd/payrecon -dir testdata/sample -as-of 2027-01-04 -expect testdata/sample/expected.csv
```

The sample has 500 invented accounts with 64 planted exceptions, plus rows that look odd but are correct. The command passes only if it finds all 64 and flags nothing else. The work list is written to `payrecon-out/exceptions.csv`.

## Input files

| File | Columns |
|---|---|
| `scheduled.csv` | `sched_id, account, period, amount, due_date` |
| `processor.csv` | `txn_id, sched_id, account, period, amount, status, date` |
| `posted.csv` | `post_id, txn_id, account, period, amount, method, date` |

- `status`: `settled`, `pending`, `failed` or `refunded`. One final row per transaction.
- `method`: `online`, `check` or `cash`. Online means it went through the processor.
- Dates are `YYYY-MM-DD`. Extra columns are ignored.
- `sched_id` in the processor file is blank for one-off payments.
- Use masked account references. The run stops if a non-ID column appears to hold a full card number.

## What it reports

| Exception | Meaning |
|---|---|
| `DOUBLE_PAY_RISK` | Already paid another way; the waiting autopay would charge again |
| `DUPLICATE_SCHEDULE` | Two autopays for one bill |
| `DUPLICATE_PAYMENT` | Bill paid more than once |
| `PARTIALLY_PAID` | Part paid, autopay has not run |
| `MISSED_AUTOPAY` | Was due, never reached the processor, not paid |
| `FAILED_AUTOPAY` | Every attempt failed, not paid |
| `SETTLED_NOT_POSTED` | Money taken, ledger does not show it |
| `POSTED_NOT_SETTLED` | Ledger shows a payment the processor does not confirm |
| `DUPLICATE_POSTING` | One payment entered more than once |
| `AMOUNT_MISMATCH` | Amounts differ |
| `MISPOSTED` | Wrong account or period |
| `NEEDS_REVIEW` | Cannot be placed safely, so a person decides |

Each run also compares processor and ledger totals. Any difference must be fully explained by the exceptions listed, or the run is rejected.

## Known limits

- Exports must first be converted to the columns above.
- A check with no period is matched only by account, exact amount and date window (`-window`, 14 days). If it does not fit exactly one bill, it goes to review.
- Without a scheduled autopay the bill total is unknown, so only repeats of the same amount are flagged.
- Fees, credits, chargebacks, partial refunds and one payment covering several bills are not modelled.

## Development

```bash
go test ./...
go run ./cmd/gensample -accounts 5000 -seed 2 -dir /tmp/sample   # fresh made-up data
```

Exit codes: 0 clean or answer file matched, 1 exceptions found, 2 bad input or totals do not tie, 3 answer file not matched.
