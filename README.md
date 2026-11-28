# GopalOne

A desktop inventory management app for a single user on a local Windows laptop. Built with
[Wails v2](https://wails.io/): a Go backend and a React + TypeScript frontend, compiled into one native binary.
Data lives in a single local SQLite file; there is no server or cloud component.

## Features

- **Masters:** companies, items (belonging to a company) and customers.
- **Purchases:** add/edit purchase bills with calculated GST and final-rate columns, plus a per-item
  last-final-rate history.
- **Sales:** add/edit orders with rate history per customer and item, optional markup %, and delivery tracking.
- **Stock:** item stock is computed from purchases and deliveries, never stored.
- **Dashboard:** customers who haven't ordered lately, with a "don't remind me" snooze.
- **Reports (Excel/PDF):** Purchase Summary, Stock Report, Sales Report, Print Delivered Orders (PDF) and
  Export Delivered Orders (one Excel per order, zipped). Each has an on-screen View.
- **Backups:** automatic daily database backups (Settings → Backups); the database path is configurable.
- **Updates:** the app can update itself from GitHub Releases.

## Development

Requirements: Go, Node.js, and the [Wails CLI](https://wails.io/docs/gettingstarted/installation).

```sh
wails dev          # live reload; also serves the UI at http://localhost:34115 for browser devtools
wails build        # production binary

cd frontend
npm test           # Vitest unit tests for pure logic in src/lib
npm run build      # type-check + Vite bundle
go test ./...      # (from the repo root) Go tests
```

After adding or changing a public method on `App` in `app.go`, regenerate the JS bindings with
`wails generate module` (any `wails dev`/`wails build` does this too).

## Project layout

- `app.go`, `main.go`: Wails entry point and the methods exposed to the frontend.
- `internal/db/`: SQLite open, path resolution and migrations.
- `internal/reports/`: Excel report writers.
- `frontend/src/`: React app (shadcn/ui + Tailwind CSS v4); shared calculation logic lives in `src/lib`.
- `docs/`: durable project context (features, decisions, data model, UI notes, work log).

## Releasing

Push a `vX.Y.Z` tag on `main`. The `build-windows.yml` workflow builds the Windows `.exe` and publishes a GitHub
Release. Schema changes are applied automatically by the migration runner the next time the app opens its database.
