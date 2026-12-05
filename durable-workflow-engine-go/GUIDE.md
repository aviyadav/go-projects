# Building & Running the Durable Workflow Engine — A Step-by-Step Guide for Go Beginners

This guide takes you from **zero Go experience** to building, testing, and running the
project from the article *"I Learned Go by Building a Durable Workflow Engine From Scratch"*.
Every command below has been **actually run and verified** in this folder
(Go 1.27.4, Windows). Just follow the steps in order.

> **What you'll build:** an "Order Fulfillment" workflow — **Payment → Inventory** —
> that saves its progress to disk after every step, so if it crashes it can load the
> saved state and *resume* instead of starting over. That "survives crashes" property
> is what **durable** means.

---

## 0. What you need (5 minutes)

1. **Install Go** (1.21+ is fine; this project was verified with 1.27.4):
   - Download from https://go.dev/dl/ and run the installer, **or**:
     ```powershell
     winget install GoLang.Go
     ```
2. **Check it works.** Open a *new* terminal (PowerShell on Windows) and run:
   ```powershell
   go version
   ```
   You should see something like `go version go1.27.4 windows/amd64`.

> No other tools are needed. The database drivers are normal Go modules —
> `go build`/`go run`/`go test` fetch them automatically on first use
> (needs internet once; after that it's offline). SQLite needs **no server
> and no C compiler** (pure-Go driver).

---

## 1. Understand the project layout (2 minutes)

Open this folder in your editor (VS Code, GoLand, anything). You'll see:

| File | What it is | Article section |
|---|---|---|
| `go.mod` | Project identity — module name + Go version | (new — the article skipped this) |
| `workflow.go` | The data: `Order`, `StepState`, and the `WorkflowTask` interface + 2 tasks | Step 1 |
| `persistence.go` | Saves/loads state in a **database** (SQLite by default, Postgres via config) — see §11 | Step 2 |
| `config.go` + `config.json` | Picks the database: `sqlite` (default) or `postgres` | (database swap) |
| `runner.go` | The orchestrator: runs tasks in order, skips finished ones | Step 3 |
| `main.go` | Runs 3 demo scenarios (success, payment failure, inventory failure) | Step 3 |
| `workflow_test.go` | Automated tests | (new — the article had none) |
| `examples/workerpool/main.go` | Goroutines + channels example | "Go's Superpowers §1" |
| `examples/errorhandling/main.go` | Custom error types example | "Go's Superpowers §2" |
| `examples/crashrecovery/main.go` | Real process crash (`os.Exit`) + resume from disk | (durability, end to end) |
| `examples/retries/main.go` | Retry wrapper with exponential backoff | Step 4 (retries) |
| `examples/customtasks/main.go` | A 5-step pipeline built from the task interface | Step 1 (extension point) |
| `examples/concurrent/main.go` | Many orders in parallel, all resumable | (concurrency + durability) |
| `examples/internal/miniengine/` | Tiny importable copy of the engine the examples share | — |
| `GUIDE.md` | This file | — |

**Key Go idea before you start:** a Go *module* is a project. `go.mod` says:
```
module durable-workflow-engine

go 1.27
```
- `module durable-workflow-engine` → the project's name (its "import path").
- `go 1.27` → the minimum Go version needed.

That's all a beginner project needs. No build files, no Makefiles, no dependencies.

---

## 2. Build the project (1 minute)

Make sure your terminal is **inside this project folder**, then:

```powershell
go build ./...
```

- `./...` means "this package and everything under it" (including `examples/`).
- **Success = silence.** No output means it compiled. 🎉
- To produce an actual `.exe` you can double-click later:
  ```powershell
  go build -o workflow-engine.exe .
  ```

**If you see an error:** read the *first* line — it gives `file.go:line: message`.
Fix that one, re-run. (Section 9 lists the bugs that were in the article's snippets.)

Run `go vet ./...` too — it's a free "basic mistake detector". No output = clean.

---

## 3. Test the project (2 minutes)

```powershell
go test -v ./...
```

- `-v` prints each test's name and PASS/FAIL.
- You should see all 3 tests pass:
  - `TestSuccessfulWorkflow` — a full run completes both steps and the state reloads from disk.
  - `TestFailureThenResumeSkipsCompletedSteps` — inventory fails, we "restart", payment is *not* re-run (idempotency!), inventory succeeds.
  - `TestLoadMissingState` — loading a non-existent order returns an error.
- `ok  durable-workflow-engine` at the end means **everything passed**.

**Beginner tip — run just one test:**
```powershell
go test -run TestSuccessfulWorkflow -v .
```

---

## 4. Run the project (2 minutes)

```powershell
go run .
```

(`go run .` compiles and runs in one step. Or run the `.exe` from Section 2.)

You'll see three scenarios play out:

### Scenario 1 — Success (`order-001`)
Both steps run, each is saved to disk, status becomes `Completed`.

### Scenario 2 — Payment failure + "restart" (`FAIL-PAY`)
Payment fails → the workflow stops, error saved. The program then **loads the state
back from disk** (pretending the app restarted) and retries payment. It fails again —
that's expected: the simulated failure is permanent for this ID. Notice `Attempts: 2`
in the final state. This is the **durability demo**: nothing was lost.

### Scenario 3 — Partial completion (`FAIL-INV`)
Payment is pre-marked as done (simulating a crash right after payment). The run
**skips payment** (`☑️ ... already completed`) and fails at inventory. After "restart",
the ID is changed to `order-003-resolved` (so the simulated failure no longer triggers)
and the workflow completes — **without re-charging the customer**. That's the whole
point of durability + idempotency.

### Inspect the saved state
After the run, a `workflow.db` file appears (the SQLite database). Two tables
hold the durable state — `orders` and `steps`. Quick peek with any SQLite tool,
or just read the `🗄️ Connected to sqlite database` line and `💾 Saved state ...`
lines in the output. (`main.go` clears the tables at startup for a clean demo;
delete `workflow.db` any time to start completely fresh.)

```powershell
Get-Item workflow.db
```

---

## 5. Run the standalone examples (optional, 5 minutes)

The article's first two code snippets are *separate* demo programs, so they live in
`examples/` (a folder can only have one `main()`):

```powershell
go run ./examples/workerpool      # goroutines + channels: 3 workers, 5 orders
go run ./examples/errorhandling    # custom errors: business vs. transient vs. success
```

- **workerpool** shows *concurrency*: workers run in parallel, so output order varies
  between runs — that's normal and expected.
- **errorhandling** shows *explicit error handling*: `errors.As` recognises the custom
  `PaymentFailedError` (don't retry), `errors.Is` recognises the network timeout
  (retry later).

### The engine examples

The root engine is `package main`, and Go cannot import a `main` package — so the
examples below share a miniature, importable copy of it in
`examples/internal/miniengine` (same three ideas: checkpoint before/after every
step, skip completed steps, record errors explicitly — but with JSON files instead
of a database, so there are no dependencies to install).

```powershell
go run ./examples/crashrecovery    # a child process really dies mid-step; the parent resumes
go run ./examples/retries          # exponential backoff, but only for transient errors
go run ./examples/customtasks      # a 5-step pipeline built from the Task interface
go run ./examples/concurrent       # 8 orders across 4 workers, then resume the failure
```

What each one demonstrates:

| Example | Takeaway |
|---|---|
| `crashrecovery` | The program re-executes itself; the child calls `os.Exit(3)` in the middle of `CreateShipment`. The parent reads the surviving state (`CreateShipment` = *in-flight*), resumes, and **skips** payment and inventory — the customer is charged once. |
| `retries` | A `retryTask` wraps any task. `errors.Is(err, ErrGatewayTimeout)` → retry with doubling backoff; `errors.As(err, &declined)` → stop immediately. Also shows a cancelled `context` aborting a backoff sleep. |
| `customtasks` | Validate → Charge → Reserve → Ship → Email. Adding a step is one small type plus one line in the pipeline slice. An invalid order stops at step 1, then completes after the data is fixed and the state is reloaded. |
| `concurrent` | Each goroutine gets its **own** runner (a runner holds a mutex and runs one order at a time), all sharing one state directory. One order fails, is reloaded from disk, and finishes without redoing completed steps. |

Each example writes its state to a fresh temp directory and deletes it on exit,
so they never touch your `workflow.db`.


---

## 6. How the engine works (read this once, 10 minutes)

```
        ┌─────────────── main.go ───────────────┐
        │  creates orders, calls runner.Run()   │
        └───────────────────┬───────────────────┘
                            ▼
        ┌─────────────── runner.go ─────────────┐
        │ for each task:                        │
        │   · skip if already Completed (resume)│
        │   · save state BEFORE running step    │
        │   · task.Execute() does the work      │
        │   · save state AFTER (success/fail)   │
        └───────┬───────────────────┬───────────┘
                ▼                   ▼
        ┌──────────────┐    ┌──────────────┐
        │ workflow.go  │    │persistence.go│
        │ PaymentTask  │    │ Save/Load    │
        │ InventoryTask│    │ JSON files   │
        └──────────────┘    └──────────────┘
```

The three ideas that make it "durable":

1. **Checkpoint after every step** — state is on disk *before* and *after* each task.
   A crash can lose at most the currently-running step.
2. **Skip completed steps (idempotency)** — on resume, steps marked `Completed` are
   not re-run, so e.g. a customer is never charged twice.
3. **Explicit errors** — every failure is a returned `error` value the runner records
   (`LastError`, `Attempts`) and saves. Nothing is silently swallowed.

---

## 7. Common beginner questions

**Q: Why is there no `go get` / `npm install` step?**
A: The engine logic uses the standard library; the only external modules are the
two database drivers (`modernc.org/sqlite`, `github.com/jackc/pgx/v5`) — check
`go.mod`. `go run`/`go build` fetch them automatically the first time.

**Q: `go run .` vs `go build` vs `go test` — when do I use which?**
A: `go build` = compile only (checks for errors). `go run` = compile + execute.
`go test` = compile + run the `_test.go` files. Use all three often.

**Q: I edited code and nothing changed when I ran it?**
A: Re-run `go run .` — Go recompiles automatically. If you built an `.exe` earlier,
make sure you're running the *new* one (rebuild with `go build`).

**Q: Can I add a third step (e.g. send a confirmation email)?**
A: Yes — copy `PaymentTask` in `workflow.go`, give it a `Name()` and `Execute()`,
then add it to the `NewWorkflowRunner(...)` call in `main.go`. That interface is
the whole extension point.

**Q: The output order in `workerpool` changes every run — is that a bug?**
A: No — that's concurrency doing its job. Workers finish in whichever order their
timers end.


---

## 8. Quick command cheat-sheet

| Goal | Command |
|---|---|
| Check Go | `go version` |
| Format code | `gofmt -w .` |
| Build (check) | `go build ./...` |
| Build an `.exe` | `go build -o workflow-engine.exe .` |
| Run the engine | `go run .` |
| Run tests | `go test -v ./...` |
| One test only | `go test -run TestSuccessfulWorkflow -v .` |
| Run an example | `go run ./examples/workerpool` (also `errorhandling`, `crashrecovery`, `retries`, `customtasks`, `concurrent`) |
| Clean saved state | `Remove-Item workflow.db` (or just re-run — tables are cleared at startup) |
| Switch to Postgres | edit `config.json` (see §11) |

---

## 9. Corrections to the article's code (so you don't get stuck)

The article's snippets are fragments — pasted together as-is they **don't compile**.
The fixes below are already applied in this repo (and marked with `NOTE` comments):

1. **`persistence.go` was missing `import "encoding/json"`** — it calls
   `json.MarshalIndent`. Added.
2. **`main.go` was missing `import "os"`** — it calls `os.RemoveAll`. Added.
3. **Scenario 3 could never fail as written**: it used ID `order-003`, but the
   simulated inventory failure only triggers for `FAIL-INV`, and the reload tried to
   load `order-003` while the file was saved as `FAIL-INV.json`. Now starts as
   `FAIL-INV` and resumes as `order-003-resolved`.
4. **`errors.Is(err, errors.New(...))` never matches** — each `errors.New` call
   creates a new error. Fixed in `examples/errorhandling` with a package-level
   sentinel `ErrNetworkTimeout` that gets wrapped with `%w`.
5. **Step timestamps were wrong**: the runner reused the *old* `StepState` (zero
   time) for `StartedAt` after a step finished. It now captures `startedAt`
   when the step begins.

---

## 10. Where to go next

- **Add retries** (article's Step 4): wrap `task.Execute` in a loop with
  exponential backoff, but only retry *transient* errors (use the
  `errors.Is`/`errors.As` pattern from `examples/errorhandling`) — see
  `examples/retries` for a working version.
- **Add a third task** (email/shipping) using the `WorkflowTask` interface —
  see `examples/customtasks`.
- **Production-grade option**: for long-running, multi-service workflows, look at
  [Temporal](https://temporal.io/) — it handles persistence, retries, and recovery
  for you (mentioned in the article's final sections).

Happy building! 🚀


---

## 11. Switching the database: SQLite → PostgreSQL via config

State now lives in a database instead of JSON files. **SQLite is the default**
(single file `workflow.db`, zero setup). To use **PostgreSQL**, change two things:

### Option A — edit `config.json`

```json
{
  "driver": "postgres",
  "dsn": "postgres://user:password@localhost:5432/workflowdb?sslmode=disable"
}
```

Then just run `go run .` — the schema (`orders`, `steps`) is created automatically
on startup. No code changes.

### Option B — environment variable (overrides the file)

```powershell
$env:DATABASE_URL = "postgres://user:password@localhost:5432/workflowdb?sslmode=disable"
go run .
```

(For SQLite, `DATABASE_PATH` overrides the file path.)

### How it works under the hood

- `config.go` → `LoadConfig()` reads `config.json` (defaults: SQLite) and applies
  env overrides.
- `persistence.go` → `OpenStore(cfg)` opens `database/sql`, creates the schema,
  and the `Store` runs identical logic for both backends — only SQL placeholder
  syntax differs (`?` for SQLite, `$1`/`$2`… for Postgres), handled by `phN()`.
- `SaveWorkflowState()` / `LoadWorkflowState()` keep the article's original
  signatures, so **`runner.go` and `main.go` logic didn't change** — only the
  startup wiring in `main()` (load config → open store → `SetStore`).
- Each save is a **single transaction** (order + all steps upserted together), so a
  checkpoint is all-or-nothing.
- Tests always use a throwaway SQLite file in a temp dir — they need no Postgres
  running. A Postgres connection failure at startup exits with a clear
  `database error: ...` message.

### One-time setup for local Postgres (if you don't have it)

```powershell
# Docker (easiest):
docker run --name workflow-pg -e POSTGRES_PASSWORD=secret -e POSTGRES_DB=workflowdb -p 5432:5432 -d postgres:16
# then set config.json dsn to: postgres://postgres:secret@localhost:5432/workflowdb?sslmode=disable
```

