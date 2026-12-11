# Decision Log

Append-only. Newest at the bottom. Each entry: **date · decision · why · alternatives
considered**. Record any decision (product or technical) that future sessions shouldn't
have to re-litigate.

---

### 2026-06-04 — Storage: SQLite, single local file
- **Decision:** Use SQLite, stored as a single `.db` file, auto-created on first launch
  in the per-user app folder resolved via Go's `os.UserConfigDir()`
  (`%APPDATA%\gopal-v2\inventory.db` on Windows).
- **Why:** Relational data (inventory) needs real queries; SQLite is zero-setup for the
  end user, reliable, and the whole DB is one portable file (backup = copy the file).
- **Alternatives:** JSON/flat files (too fragile/slow as data grows); server/cloud DB
  (unneeded — single user, local only).

### 2026-06-04 — Users: single-user, local only
- **Decision:** Design for one user on one machine. No auth, no sync, no server.
- **Why:** That's the client's actual use case. Keeps everything simple.
- **Alternatives:** Multi-user shared / multi-device sync — deferred; data layer kept
  swappable should this ever change.

### 2026-06-04 — SQLite driver: modernc.org/sqlite (pure Go)
- **Decision:** Use the pure-Go `modernc.org/sqlite` driver.
- **Why:** No CGO/gcc toolchain required — keeps `wails dev` simple on Mac and makes the
  eventual Windows build far less painful.
- **Alternatives:** `mattn/go-sqlite3` (CGO; faster but cross-compilation headaches).

### 2026-06-04 — Version control: local git only
- **Decision:** Initialize git locally; no remote/GitHub for now.
- **Why:** Gives durable history and makes the repo (incl. `docs/` context) portable
  between Mac and Windows. Remote can be added later.

### 2026-06-04 — Windows build: deferred
- **Decision:** Develop on Mac with `wails dev`; figure out Windows packaging closer to
  delivery (likely on a Windows machine or via CI).
- **Why:** Wails Mac→Windows cross-compilation is unreliable; packaging doesn't block
  development.

### 2026-06-04 — Cross-session context lives in repo `docs/`
- **Decision:** Keep all durable project context in committed `docs/` files; Claude
  memory is secondary (machine-local, doesn't travel to Windows).
- **Why:** The repo is the portable source of truth that survives across sessions and
  machines.

### 2026-06-04 — UI: shadcn/ui + Tailwind v4, light theme only
- **Decision:** Build the frontend with **shadcn/ui** (new-york style, **neutral** base)
  on **Tailwind CSS v4**, with a **light-only** theme. Nunito as the UI font; `@/` path
  alias → `src/`. Components live in `src/components/ui/` (owned, editable, copied in by
  the shadcn CLI — not a runtime dependency).
- **Why:** shadcn gives accessible, sleek table/form/dialog primitives ideal for a
  data-entry app, with nothing phoning home (fits a single-user offline Windows app).
  Light-only matches a business/office use case and keeps setup simple.
- **Alternatives:** plain React + CSS (slower to a polished look); Tailwind v3 (mature
  but being superseded); dark/both themes (deferred — easy to add later via a `.dark` block).

### 2026-06-04 — Frontend toolchain bumped to current
- **Decision:** Upgrade the template's 2022-era toolchain: Vite 3→6, TypeScript 4.6→5.9,
  `@vitejs/plugin-react` 2→4. React stays on 18.
- **Why:** shadcn's CLI and Tailwind v4 tooling expect modern Vite/TS; the old versions
  fight the tooling. Verified `npm run build` and `go build ./...` (embed) still pass.

### 2026-06-05 — Routing: react-router-dom with HashRouter
- **Decision:** Use `react-router-dom` for multi-page navigation, wrapped in
  **`HashRouter`** (not `BrowserRouter`). Top-of-app **nav chips** (`NavLink`) are the
  primary navigation; add a page by creating it under `src/pages/`, then adding a
  `<Route>` in `App.tsx` and a chip entry in `src/components/Nav.tsx`.
- **Why:** The app is served from inside the Wails webview (no real HTTP server / history
  API for deep links); `HashRouter` routes purely via the URL fragment, which is robust in
  that embedded/`file://`-style context. `react-router` is the standard and scales as the
  page count grows.
- **Alternatives:** Hand-rolled `useState` view switch (fine for 2 pages, gets messy as
  pages/links grow); `BrowserRouter` (needs server-side fallback routing — fragile in a
  webview).

### 2026-06-07 — shadcn components are React-19 style on React 18 → avoid `asChild` over our `Button`
- **Decision:** Don't wrap our shadcn `Button` in a Radix `asChild` trigger
  (`PopoverTrigger`/`DropdownMenuTrigger`/etc.). Instead let the Radix `*Trigger` render its
  own real `<button>` and style it with `cn(buttonVariants({...}), "...")`.
- **Why:** The generated shadcn (new-york) components are the **React 19** style — `Button`
  is a plain function component that takes `ref` as a prop, with **no `forwardRef`**. The
  project runs **React 18.3.1**, where a function component can't receive a `ref`. So an
  `asChild` trigger's ref silently fails to attach (console warns *"Function components
  cannot be given refs"*), Radix has no element to anchor to, and e.g. the Popover never
  opens. Hit this with the Add Purchase Bill date picker.
- **Alternatives:** (a) Upgrade to React 19 — deferred (no need yet; wider blast radius).
  (b) Add `forwardRef` back to `Button` — diverges from the shadcn template. The styled
  `*Trigger` approach is local and keeps the templates untouched.
- **Note:** Calendar day-buttons pass a ref to `Button` too; on React 18 that only disables
  keyboard focus-follow (harmless), not clicks.

### 2026-06-09 — Navigation: persistent collapsible sidebar (not burger + chips)
- **Decision:** Replace the top-bar nav chips with a **persistent left sidebar** (shadcn
  `sidebar`, `collapsible="icon"`) holding **grouped** links; a header trigger collapses it
  to an icon-only rail. Deleted `Nav.tsx`; the guard + nav live in `AppSidebar.tsx`.
- **Why:** This is a desktop business app run maximized all day — a burger menu is a
  space-saving *mobile* pattern that hides nav behind a click for no benefit here. A
  persistent sidebar keeps every page one click away, **groups** related screens (scales as
  pages grow), and **collapses to a rail** to reclaim width for the wide bill grid — which is
  the only real reason you'd want a burger. Running chips *and* a sidebar would be two
  redundant nav systems.
- **Alternatives:** Burger + overlay sidebar + chips (user's first idea — redundant, nav
  hidden); keep chips (doesn't scale / no grouping).

### 2026-06-09 — Saved-bill calc columns: recompute with the *live* item GST%
- **Decision:** The Saved Bills view recomputes the calculated columns (GST amount, totals,
  rates) from the stored raw fields, looking up **GST%** from the **current** item master by
  `(name, pack size)` — `purchase_bill_items` stores `item_pack_size` but **not** `gst_percent`.
  Missing item → GST% 0.
- **Why:** Keeps the read UI scoped (no schema change) and the formula in one place
  (`src/lib/purchaseBill.ts`). Fine while GST rates are stable.
- **Limitation / follow-up:** A bill is a historical document; if an item's GST% later
  changes, the saved bill's recomputed totals shift with it. The correct fix is to **snapshot
  `gst_percent` onto `purchase_bill_items` at save time** (schema + AddPurchaseBill change) —
  deferred until we decide we need it.

### 2026-06-09 — Company is a master list (like Items); no FK on the bill yet
- **Decision:** Promote the bill's **Company** from a free-text field to a **master list**
  (`companies` table, `name` PK — just a name for now). It gets its own *Masters* page and is
  picked/created inline on the bill via `CompanyCombobox` + `NewCompanyDialog`, exactly
  mirroring the Items pattern. `purchase_bills.company` still stores the **name as text**
  (no foreign key yet).
- **Why:** Consistency and data hygiene — companies recur across bills, so they belong in a
  master (enables future columns: GSTIN, address, etc.). Skipping the FK for now avoids
  reordering/altering the existing `purchase_bills` migration (FK would need `companies` to
  exist first) while there's no real data to protect.
- **Follow-up:** add `FOREIGN KEY (company) REFERENCES companies(name)` once we do a schema
  reset/migration pass; company edit/delete; more company columns.

### 2026-06-09 — Company↔bill link: surrogate `companies.id` + FK (supersedes "no FK yet")
- **Decision:** Reverse the earlier "no FK yet" call. `companies` now has an
  **`id INTEGER PK AUTOINCREMENT`** with `name TEXT UNIQUE`; `purchase_bills.company` is
  replaced by **`company_id INTEGER NOT NULL` with `FOREIGN KEY (company_id) REFERENCES
  companies(id)`**. Migrations reordered so `companies` (id 2) is created before
  `purchase_bills` (id 3). `db.PurchaseBill` gains `companyId` (written) + read-only
  `companyName` (JOIN on read); `ListPurchaseBills` JOINs `companies` for the name.
- **Why:** User chose the more future-proof shape — a surrogate id means renaming a company
  doesn't orphan its bills, and FK enforcement (already on via `_pragma=foreign_keys(1)`)
  guarantees every bill points at a real company. Worth doing now while there's no data.
- **Cost:** This **edits existing migrations**, so the dev DB must be reset (delete
  `inventory.db`) to pick it up — fine per the current iteration policy (no real data yet).
- **Still open (at the time):** company edit/delete. (Shipped 2026-06-15; company stays
  name-only — no extra columns planned.)

### 2026-06-09 — Configurable DB location, persisted in config.json
- **Decision:** The database file is user-selectable (Settings → Database). The active path is
  persisted in **`config.json`** (`{ "dbPath": … }`) next to the default DB; startup resolves
  it via `db.ActivePath()` (configured path, else default) and opens with `db.OpenAt`. Support
  **open-existing**, **create-new** (native Wails `OpenFileDialog`/`SaveFileDialog`), and
  **wipe** (`db.WipeAt` deletes the file + sqlite sidecars, then re-`OpenAt` to recreate the
  schema). Switching opens the new DB **first**, swapping the live `*sql.DB` only on success.
- **Why:** Lets the user point the app at a backup / a synced file / a fresh database, and
  start over cleanly — without touching the binary. Persisting makes the choice stick.
- **Resilience:** if the saved path fails to open at startup, fall back to the default and
  reset the config so a bad/removed path can't brick the app.
- **Refresh after switch:** the frontend does a full `window.location.reload()` rather than a
  cross-page cache-invalidation system — simplest reliable way to re-read every page's cached
  data against the new DB.
- **Note:** the wipe confirm uses a **controlled** `AlertDialog` (not `AlertDialogTrigger
  asChild` over our `Button`) per the React-18 ref decision above.

### 2026-06-09 — Pattern: data-entry pages must guard submit + wire the dirty/leave warning
- **Decision:** Every page with a data-entry form follows the same two rules (established by
  Add Purchase Bill; now also Items and Companies):
  1. **Submit guard** — derive an `isValid` boolean and `disabled={!isValid}` on the submit
     button; also early-return from the handler if `!isValid`. Required fields count as
     **filled when non-empty after `.trim()`** — note `0` is a valid filled value (don't treat
     it as empty). If only *some* fields are required, validate exactly those (e.g. a bill line:
     item + the four numeric inputs; Discount/Remarks optional).
  2. **Unsaved-changes guard** — derive `isDirty` (any required/meaningful field has content),
     then `useEffect(() => setDirty(isDirty), [isDirty, setDirty])` and
     `useEffect(() => () => setDirty(false), [setDirty])` (clear on unmount). The sidebar
     (`AppSidebar`) intercepts nav while `dirty` and shows the "Discard unsaved changes?"
     `AlertDialog`. Resetting the form after a successful save clears dirty automatically.
- **Why:** Consistent, predictable data entry — you can't submit half-filled records, and you
  can't lose typed-but-unsaved work by navigating away. Codified here so **all future pages
  follow it** without re-deciding.
- **Source of truth for `{dirty,setDirty}`:** `src/components/UnsavedChanges.tsx`
  (`useUnsavedChanges`).

### 2026-06-09 — Client feedback (batch 1): date format, formula, totals, window, borders
- **Date format = `dd-mmm-yyyy`** (month in words), as a shared pattern. All date display/entry
  goes through `frontend/src/lib/date.ts` (`formatDate`/`todayDate`/`parseDate`). Future date
  fields must reuse it (don't hand-roll formats). Client wanted the month spelled out for clarity.
- **Final Rate formula corrected** to `(Bill Value / (Tax Qty + D Qty)) / Pack Size` (was
  `× Pack Size`) in the shared `lib/purchaseBill.ts` — applies to Add + Saved Bills.
- **Running totals** now cover every line column **except** Pack Size, GST %, Billing Rate,
  Final Rate, Remarks (those don't sum meaningfully) — i.e. Tax Qty, Tax Value, D Qty, D Value,
  GST Amount, Tax Bill Amount, Bill Value, Discount, in both the Add footer and Saved detail.
- **Window starts Maximised** (`options.Maximised`), not kiosk fullscreen — keeps the OS title
  bar. Paired with an in-app **Logout** (sidebar footer → `App.Quit()` → `runtime.Quit`) behind
  a "Close GopalOne?" confirm, so a misclick can't kill the app mid-entry.
- **Input borders darkened**: `--input` set heavier than `--border` (cards/tables unchanged) so
  entry boxes are visible on the client's bright/low-contrast screen.

### 2026-06-10 — Items belong to a company (company FK); bill is company-first
- **Decision:** An item belongs to a company. `items` gets a surrogate **`id` PK** + **`company_id`
  FK** → companies(id), unique `(company_id, name, pack_size)` (same item name can exist under
  different companies). `purchase_bill_items` now references **`item_id`** → items(id) (replacing
  the stored `item_name`/`item_pack_size` + composite FK); the bill read JOINs `items` for
  name/pack/GST. Migrations reordered: companies(1) → items(2) → purchase_bills(3) →
  purchase_bill_items(4).
- **Bill flow:** the user picks the **company first**; line-item dropdowns are then fetched per
  company via `ListItemsByCompany` (not a global cache) and are disabled until a company is set.
  Changing the company when lines already have items **resets the line grid after a confirm**
  (items are company-scoped). The on-the-fly add-item dialog **defaults its company to the bill's
  company** but allows changing it; if changed to a *different* company the item is saved to the
  master only (not attached to the current line).
- **Why:** Items genuinely belong to a supplier/company in the client's workflow; this prevents
  cross-company item mix-ups and lets the same name exist per company. Surrogate id keeps it
  consistent with the companies decision and survives renames.
- **Supersedes:** the Saved Bills "live-GST-map via ListItems" note — GST/name/pack now come from
  the `items` JOIN on the line's `item_id` (still the *current* master value, not an as-billed
  snapshot).
- **Cost:** edits existing migrations → dev DB must be reset (delete `inventory.db` or Settings →
  Wipe).

### 2026-06-10 — Bill edit = full overwrite; delete with confirm; reuse the add form
- **Decision:** Renamed "Saved Bills" → **View/Edit Bills**. Editing a bill opens the **same
  purchase-bill form** (`AddPurchaseBill`) at `/purchase-bills/:id/edit` (route param), prefilled
  from `GetPurchaseBill`. Saving is a **complete overwrite**: `UpdatePurchaseBill` does
  `UPDATE` header + `DELETE` all `purchase_bill_items` + re-insert — no line diffing.
  **Delete** (`DeletePurchaseBill`) is offered from the bill detail behind a confirm dialog;
  line items go via the `ON DELETE CASCADE`.
- **Why:** The form already has all the company-first item logic, calc columns, totals, and
  dialogs — reusing it avoids duplicating ~500 lines. "Complete overwrite" matches the client's
  mental model (re-enter the bill) and keeps the backend simple/robust vs. per-line diffing.
- **Edit entry point:** from the read-only detail (row → view → Edit/Delete), per the screen's
  view-then-edit flow.
- **Note:** the delete confirm uses a **controlled** `AlertDialog` (React-18 ref note). Edit
  navigation is programmatic (`navigate`), so it isn't intercepted by the sidebar unsaved guard;
  the handler clears `dirty` before navigating.

### 2026-06-15 — Masters edit/delete; reference-guarded delete; rename-only company
- **Decision:** Items and Companies each get per-row **Edit** + **Delete**. Edit opens a
  **controlled dialog** (`EditItemDialog` / `EditCompanyDialog`) reusing the add fields —
  the item edit can also reassign the item's company. Delete uses a **controlled
  `AlertDialog`** (React-18 ref note). Backend: `UpdateItem`/`DeleteItem`,
  `UpdateCompany`/`DeleteCompany`.
- **Reference guard:** delete is refused in Go (an explicit COUNT, not raw FK failure) when
  rows still reference the master — items/bills for a company, bill lines for an item — and
  returns a friendly count message surfaced on the page.
- **Company stays name-only:** the client scope here is **edit/delete only, no schema change**.
  (GSTIN/address columns are **not** planned — don't add them unless the client asks.)
- **Items search:** a single search box filtering by item **or** company name (doubles as
  filter-by-company), instead of a separate company dropdown — no new Select component, and it
  covers the "search / filter by company" need in one control.

### 2026-06-15 — Indian number format; lightweight sortable/filterable tables; bills sorted by date
- **Decision:** All money renders **Indian-style** (`en-IN` lakh/crore grouping, 2 decimals) and
  quantities as **whole numbers** with the same grouping. Implemented as two helpers in
  `frontend/src/lib/purchaseBill.ts`: `fmt` (money) keeps its name so existing money render sites
  need no change; `fmtQty` (qty) is applied to the quantity totals/cells (SavedBills detail +
  AddPurchaseBill totals). Both use module-level `Intl.NumberFormat` instances and NaN-guard.
- **Tables:** list tables are made sortable + filterable with **lightweight custom** helpers, not a
  table library (user choice): `useTableSort` hook (`@/hooks`) + `SortableHeader` (`@/components`),
  paired with the existing `useMemo` search pattern. Tables with a date column add a
  `DateRangeFilter` (Popover + range `Calendar`, reusing the single-date picker pattern from
  AddPurchaseBill; trigger styled via `buttonVariants`, not `asChild`, per the React-18 ref note).
- **View/Edit Bills list** columns reordered to **Company · Date · Bill number · Qty · Amount** (superseded 2026-11-30: now Bill number · Date · Company · Qty · Amount)
  (Qty = Σ(taxQty+dQty); replaces the item-count column) and **defaults to date-descending**
  (newest first); unparseable dates sort to the bottom (epoch fallback). Date-range `to` bound is
  treated as **end-of-day** so the upper day is inclusive.
- **Why:** client feedback. `en-IN` is the correct grouping for the client's locale; a shared
  formatter keeps it consistent and one-line to change. Lightweight helpers avoid a dependency for
  3 small tables while still giving consistent sort/search/range UX. No backend/schema change.
- **Alternatives:** TanStack Table (rejected for now — overkill for 3 tables, adds a dep);
  per-site `toLocaleString` (rejected — drifts, easy to miss a site).

### 2026-06-15 — Navigation: flat top bar (supersedes the 2026-06-09 collapsible sidebar)
- **Decision:** Replace the persistent collapsible **left sidebar** with a **flat, always-visible
  top navigation bar** (`src/components/TopNav.tsx`): the GopalOne wordmark + every page as a link
  in one horizontal row (Dashboard · Add Purchase Bill · View/Edit Bills · Items · Companies), with
  Settings + Logout on the right. App shell becomes `div.flex.h-svh.flex-col` › `TopNav` ›
  `<main className="flex-1 overflow-auto …">`. Deleted `AppSidebar.tsx` and the now-unused
  `ui/sidebar.tsx` primitive. The unsaved-changes guard + quit confirm moved into `TopNav` unchanged.
- **Why:** Client feedback — he's uncomfortable with the sidebar, keeps **forgetting it's
  collapsible** (forgets to open/close it), and finds **vertical scrolling more natural** than a
  side rail. A flat bar keeps every page one click away with **nothing hidden** to forget about.
- **Supersedes:** the 2026-06-09 "persistent collapsible sidebar" decision. The sidebar's main
  justification was reclaiming width for the wide Add-Bill grid by collapsing — a top bar gives
  every page **full width permanently**, so that need is gone (bonus: smaller bundle, no sidebar
  primitive).
- **Chosen layout:** flat/all-visible over grouped dropdowns — dropdowns would re-introduce the
  same "hidden behind a click" problem that bothered the client. Group labels (Purchases/Masters)
  dropped; only 5 destinations, so a single row is clear on the maximised window.

### 2026-09-20 — Reports: card-grid page, Excel via excelize, math computed in the frontend
- **Decision:** New `/reports` page laid out as a **card grid** — one `Card` per report type,
  each owning its controls — so future reports are just more cards, not a redesign. First
  report: **Purchase Summary**, a line-item register (not aggregated) over a chosen date range
  or all bills. Added **`github.com/xuri/excelize/v2`** (pure Go, no CGO) as the project's first
  Excel dependency. **All report math (GST amount, totals, rates) is computed in the frontend
  via the existing `calcLine`** (`lib/purchaseBill.ts`) and handed to Go as finished rows; the
  new `internal/reports` package + `App.ExportPurchaseSummary` only lay those rows out into a
  workbook and save it (native Save dialog, mirroring `CreateNewDatabase`'s file-dialog
  pattern) — Go never re-derives the formulas.
- **Cell types/formats (explicit client ask — not left as text):** Date is a genuine Excel date
  cell with a custom `dd-mmm-yyyy` format (matches the app's own date style, still sortable);
  numeric cells are real numbers, "accounting-style": money columns (Tax Value, D Value, GST
  Amount, Tax Bill Amount, Bill Value, Billing/Final Rate, Discount) get `#,##0.00`;
  quantity/rate-support columns (Pack Size, Tax Qty, D Qty, GST %) get plain `0.00`, no
  separator; HSN stays a plain integer (`0`). A bold Totals row sums the same columns as the
  Add/View Bill line-items grid footer.
- **Read-side addition:** `items.hsn` (already existed, migration 2) is now also joined into
  `PurchaseBillItem` (`ListPurchaseBills`/`GetPurchaseBill`) since the report needs it — no
  schema/migration change.
- **Why:** Client wants a Reports area that will grow to hold several report types; the
  card-grid avoids relayout later. Formulas were kept single-sourced per the existing
  `lib/purchaseBill.ts` rule (CLAUDE.md) rather than reimplemented in Go. Real typed date/number
  cells (not text) were an explicit client requirement so the workbook is directly
  sortable/summable in Excel.
- **Alternatives considered:** a bill-level-totals-only report or a two-sheet (details +
  summary) workbook — client chose the detailed line-item register for v1; other layouts
  (single-purpose page, list+detail panel) were considered for the Reports page and rejected in
  favor of the card grid for extensibility.

### 2026-10-14 — Dashboard: lapsed-customers card; order detail becomes a route
- **Decision:** Dashboard shows each customer's latest order, oldest first, **top 10, no
  day cut-off** ("for now"); name, date, days ago, value; row → order detail. Customers with
  no orders are omitted (no order to show/link). Value is the ex-GST Final Amount, same as
  View/Edit Orders (`finalAmountOf` moved to `lib/salesOrder.ts`, shared). "Days" = whole
  calendar days from today's date to the order's date.
- **Order detail is now routable** (`/orders/:id`; SavedOrders reads `useParams`) — it was
  local state, which a dashboard link couldn't target. Frontend-only; no Go/schema change.
- **Open for the client:** a cut-off (e.g. only ≥30 days) and whether pending orders should
  count as "ordered" were assumed (yes, all orders count).

### 2026-10-14 — Reports page: expanding list rows instead of cards
- **Decision:** replace the card grid with a one-line-per-report list; clicking a row
  expands its options inline (one open at a time). Local `ReportRow` with a native button.
- **Why:** client feedback — he dislikes the card UI and wants "click the report line to
  get its options". Pure presentation change; report logic/state untouched.
- **Alternatives rejected:** left list + right detail panel (more layout work, little gain
  at this report count); rows that open a dialog (extra click/popup per report).

### 2026-10-14 — Self-update relaunch must wait for the old process (single-instance lock)
- **Decision:** the updater now starts the new exe with `--relaunch`; `main()` sleeps 3s
  before `wails.Run` when it sees that flag. Download also uses a 10-min `http.Client`
  timeout instead of `http.Get`.
- **Why:** `SingleInstanceLock` was added after the updater. The old process relaunched the
  exe *then* quit, so the new one saw the old still running, forwarded to it and exited —
  and the old then quit: the client saw the app hang on "Downloading and installing…" and
  close/never come back. Found by code reading; **not reproduced** (Windows-only path).
- **Alternatives:** a detached `cmd /c ping … & start` helper (needs Windows-only
  SysProcAttr build tags); a fixed sleep is simpler and portable.

### 2026-09-20 — In-app self-update: minio/selfupdate, ldflags version, checksum-verified
- **Decision:** Add a manual **"Check for Updates"** button (Settings → Updates), not a
  background/startup auto-check — the app ships as a single portable `.exe` (no
  installer), so the previously-manual "download and replace the file" step is now
  automated on request. Used **`github.com/minio/selfupdate`** to actually replace the
  running executable rather than hand-rolling the rename/relaunch dance — it has explicit
  Windows support and handles the platform-specific edge cases of overwriting a currently
  running binary, which is genuinely tricky and not something worth re-inventing/risking
  for a feature that can't be end-to-end tested on the macOS dev machine. It keeps the
  previous binary as `<exe>.old` (`Options.OldSavePath`) — one rollback generation instead
  of deleting the old build outright.
- **Version embedding:** the binary previously had **no version string anywhere** — added
  `var version = "dev"` in `main.go`, set at release-build time via
  `wails build -ldflags "-X main.version=$tag"` in `build-windows.yml` (confirmed `wails
  build` passes `-ldflags` through to the Go linker). `"dev"` (the `wails dev` default)
  doubles as a safety marker: the version-compare logic never reports an update available
  when the current version fails to parse as `vMAJOR.MINOR.PATCH`, so a stray click during
  local development can't trigger the destructive replace path.
- **Integrity check:** `build-windows.yml` now also emits a `.sha256` file next to the
  `.exe` (one extra `sha256sum` line) and publishes it as a release asset; the update
  check fetches it and passes it to `selfupdate.Apply` for verification before the binary
  is replaced. An older release cut before this shipped simply has no checksum asset —
  tolerated, verification is just skipped for that case.
- **Split for testability:** `internal/updater.Check` (network + JSON + numeric version
  comparison) is pure/portable and unit-tested directly (table-driven `isNewer` cases incl.
  the `"v0.10.0" > "v0.9.0"` double-digit case that a naive string comparison gets wrong,
  plus an `httptest`-mocked GitHub API response) — verified live against the real repo too
  (`go run` a throwaway script hitting `api.github.com/repos/thegamer1907/gopal-v2` for
  real). The actual file-replace (`App.DownloadAndInstallUpdate`) is hard-guarded to
  `runtime.GOOS == "windows"` and **could not be exercised on the macOS dev machine** —
  it needs a real Windows run (or a `windows-latest` CI job) to fully verify.
- **Why:** client asked specifically for an in-app button, not an automated background
  check. Numeric version comparison avoids a real bug class (lexicographic string compare
  breaks past single digits). Checksum verification and the rollback backup are cheap
  additions given the library and CI already do most of the work.
- **Alternatives considered:** hand-written PowerShell helper script + detached process
  (rejected — more code to get right on a platform I can't test locally, and a
  dynamically-written-and-executed script is also more likely to draw antivirus/Defender
  suspicion than a library-driven in-process replace); switching to an NSIS
  installer (rejected — bigger change to the whole release pipeline for a problem the
  portable-`.exe` self-replace pattern already solves).

### 2026-09-26 — Date format: dd-mmm-yyyy → dd-mmm-yy (2-digit year), no data migration
- **Decision:** Client feedback — dates should show a 2-digit year (`09-Jun-26`), not the
  4-digit `09-Jun-2026` used until now. Changed `formatDate` (`frontend/src/lib/date.ts`)
  to always write the 2-digit form going forward, and made `parseDate` **permanently**
  tolerant of *both* a 2-digit and the legacy 4-digit year (a 2-digit year expands as
  `2000 + yy`) rather than doing a one-time cutover. Added a new `displayDate(raw)` helper
  that normalizes any stored string to the current display form, and used it everywhere a
  raw stored date string was shown or passed along (`SavedBills.tsx`'s list row and detail
  header, `AddPurchaseBill.tsx`'s edit-prefill, `Reports.tsx`'s Excel row-building).
  `internal/reports/purchase_summary.go`'s Excel date column/format also moved to
  `dd-mmm-yy` — safe to make that the *only* layout Go understands, since the frontend
  now always normalizes before building a report row.
- **Why no data migration:** the real database already has 28+ bills stored with
  4-digit-year strings (dates are stored exactly as entered and never rewritten — see
  `docs/DATA_MODEL.md`). A `parseDate` tightened to *require* 2 digits would have stopped
  parsing every existing bill, silently breaking sort order (falls back to epoch),
  date-range filtering (excludes every old bill), the Add/Edit Save button (every existing
  bill would look "invalid" the moment it's opened), and the Excel export's date column.
  Making the parser permanently tolerant of both forms, plus normalizing at display time,
  fixes the client's complaint (every bill now *shows* `dd-mmm-yy`, old and new alike)
  without touching a single stored row — lower risk than a rewrite migration, and it keeps
  working automatically if the format is ever adjusted again.
- **Left alone:** the calendar popup's own month/year heading (e.g. "September 2026") is
  react-day-picker's own internal caption (`captionLayout="label"`, no custom
  `formatCaption`) — independent of `lib/date.ts`, and a full month name + 4-digit year is
  the normal convention for a date-picker's own header, not what the client's feedback was
  about.

### 2026-09-26 — Customers master: required fields, merged Address column
- **Decision:** First piece of a new **Sales** feature — a Customers master
  (`id, name, nick_name, address1, address2, city, state, pincode, gstin, mobile`),
  built as a new page mirroring the Companies/Items master pattern exactly (add-form
  card, sortable/searchable table, controlled Edit dialog, controlled Delete confirm).
  **Required fields: Name and City only** — every other field (including GSTIN and
  mobile) can be blank and filled in later via Edit; real customer records are often
  captured incrementally. **State is a picker** populated from a fixed `INDIAN_STATES`
  array (`frontend/src/lib/indianStates.ts`, the current 28 states + 8 union
  territories) rather than free text or a normalized lookup table — the list is small
  and effectively static, so a DB table for it would be overkill.
- **List table shows every field**, but **Address 1 and Address 2 are merged into a
  single "Address" column** (comma-joined, skipping the join when Address 2 is blank)
  rather than two separate columns — both were explicit client choices when asked.
- **`DeleteCustomer` was unguarded at first** (nothing referenced `customers` yet); now
  guarded the same way as `DeleteCompany`/`DeleteItem` (`COUNT(1)` against `sales_orders`)
  — see the 2026-09-26 Add Order entry below, which introduced that FK.
- **No format validation** on GSTIN/pincode (plain required-vs-optional checks only) —
  consistent with how Items/Companies treat their fields; both are plain text `Input`s,
  not `NumberInput`, since they're identifiers rather than quantities (same reasoning as
  `bill_number`). **Mobile is the one exception** (see client-feedback revision below).
- **Revised after client manual-testing feedback (same day):**
  - The State picker shipped first as a shadcn `Select` dropdown (`npx shadcn@latest add
    select`); the client asked for the same type-to-filter combobox interaction already
    used for Company/Item on Add Purchase Bill instead. Replaced with a new
    `StateCombobox` (`frontend/src/components/StateCombobox.tsx`, same shape as
    `CompanyCombobox` but for a plain string list, no "add new" option since the list is
    closed) and **removed `components/ui/select.tsx` entirely** — nothing uses it now.
  - Mobile got dedicated validation: **must be exactly 10 digits if provided at all**
    (still optional — empty is fine). `MobileInput` (mirrors `NumberInput`'s
    digit-filtering approach) blocks non-digit characters and caps length at 10; Add/Save
    is disabled and an inline error shows for a partial (1-9 digit) number.
- **Backend shape diverges slightly from Company/Item:** `AddCustomer`/`UpdateCustomer`
  take/return a whole `db.Customer` struct rather than flat parameters — with 9 editable
  fields, a flat signature would be unwieldy; this matches how `PurchaseBill`/
  `PurchaseBillItem` are already passed as structs elsewhere in this codebase.
- **Why:** client-specified fields and picker requirement; required-fields and
  list-column choices were explicit client decisions (not required-by-default the way
  Company's `name` is, since a customer record is realistically built up over time).

### 2026-09-26 — Migration policy clarified: additive is auto-safe, breaking needs care
- **Decision:** Explicitly split the schema-change policy in two, and wrote it down
  (`docs/DATA_MODEL.md`, `CLAUDE.md`) after the client asked how the `customers` table
  (this session) would reach their existing database without losing anything:
  1. **Additive changes** (new table, new column with a `DEFAULT`) are appended to the
     `migrations` slice in `internal/db/migrate.go` as always, and need **no manual step
     for the client at all** — `migrate()` (tracked via `schema_migrations`) applies only
     what's new the next time the app opens the database, production data included, and
     never touches an existing table/row. This was already how the migration runner
     worked; what changed is making the guarantee explicit rather than implicit.
  2. **"Reset/wipe the database"** — previously the blanket instruction for "the schema
     changed" — is now documented as a **local-development-only** convenience, for
     iterating on a migration's shape before it ships, on a machine/table with nothing
     worth keeping. It must never be suggested for the client's database again.
  3. **Breaking changes** (rename/retype/drop an existing column) are called out as
     needing a real, hand-written migration that transforms existing rows (or an explicit
     client conversation about what would be lost) — `CREATE TABLE IF NOT EXISTS` cannot
     rescue data out of a column that's disappearing, so this category cannot be handled
     the same way as #1.
- **Why:** the client now has real, irreplaceable business data (companies, items,
  purchase bills, and going forward customers) — the original "delete the dev DB to reset
  it" guidance in `docs/DATA_MODEL.md`/`CLAUDE.md` was written before any of that existed
  and, read literally today, could be misapplied to the client's production file. Writing
  the distinction down prevents a future session (or a rushed moment in this one) from
  suggesting a wipe as a shortcut for what should be an automatic, zero-risk update.
- **Not a code change** — `internal/db/migrate.go`'s actual behavior is unchanged; this
  is a documentation/process correction to match what the runner already safely does.

### 2026-09-26 — Add Order: global item search, reuse over new components, derived rate history
- **Decision:** First functional piece of the Order Book — a `/orders/new` page mirroring
  Add Purchase Bill, with three deliberate departures the client confirmed:
  1. **Item columns show Pack Size, GST %, *and* HSN** (full item-master visibility),
     even though only Pack Size feeds this order's math (`Rate × Qty × Pack Size`) — GST%/
     HSN are shown for reference, not yet used in any formula.
  2. **No order number for v1** — the internal `sales_orders.id` is the only identifier;
     add a real number later if the client needs one to reference orders with customers.
  3. **Quick-add customer reuses `EditCustomerDialog`** (extended with a create mode)
     rather than a separate lightweight dialog, so a quick-added customer gets the exact
     same full 9-field form as the Customers page, not a stripped-down version.
- **Item search is global (`ListItems()`), not company-scoped** like Add Purchase Bill's
  `ListItemsByCompany` — there's no company on this page's header to scope by, so every
  item in the catalog is eligible for an order line. `ItemCombobox` was extended (not
  replaced) with an opt-in `showCompany` prop so the same component now disambiguates
  same-named items across companies here, while Add Purchase Bill's already-shipped look
  is untouched (prop defaults off).
- **New `CustomerCombobox`** (mirrors `CompanyCombobox`) filters by name, nickname, *or*
  city and shows a composite "Name (Nickname) · City" label — a plain name-only filter
  (like `CompanyCombobox`) wouldn't be enough to tell similarly-named customers apart.
- **Rate history is derived, not a separate table.** The client asked for the Rate field
  to prefill from the latest rate a customer previously paid for an item, plus an info
  button showing the full history. Rather than a table that has to be kept in sync, this
  queries `sales_order_items` JOINed to `sales_orders` for that `(customer_id, item_id)`
  pair — every past order already *is* the history. `RateHistory`/`GetRateHistory` return
  rows ordered by `id` only (a cheap tie-break); the **frontend sorts by parsed date**
  (`AddOrder.tsx`, `RateHistoryDialog.tsx`) since the stored date is free text, not a
  SQL-sortable value — same reasoning as every other date sort in this app. Prefill fires
  once, when an item is picked, using whichever customer is selected at that moment; it
  does not retroactively refresh an already-filled line if the customer changes afterward
  — the described workflow is customer-first, then items, so this covers the real case
  without tracking "was this rate manually edited."
- **`DeleteCustomer` gained a reference guard** (see the Customers-master entry above) —
  `sales_orders.customer_id` is the first real FK into `customers`, so the previously
  "nothing references it yet" unguarded delete would otherwise hit a raw SQLite
  foreign-key-constraint error the moment a customer with orders was deleted.
- **Backend scope is Add-only**, matching "build the Add Order page first": only
  `AddSalesOrder` exists. `sales_orders`/`sales_order_items` are still designed in full now
  so the schema doesn't need reshaping when View/Edit Orders (List/Get/Update/Delete)
  arrives later.
- **Shared calc in a new `lib/salesOrder.ts`** (`calcOrderLine`), mirroring
  `lib/purchaseBill.ts`'s "one formula, reused not re-derived" rule, so View/Edit Orders
  doesn't re-derive Final Amount later.

### 2026-09-26 — Add Order client feedback: lock items to a chosen customer; switch-customer prompt
- **Decision:** Two rounds of manual-testing feedback, applied the same day Add Order
  shipped:
  1. The item picker is now **disabled until a customer is chosen** (placeholder: "Select
     a customer first") — rate-history prefill needs a customer to look up against, so
     picking an item first was never actually useful.
  2. **Changing the header customer after lines already have items** no longer just
     applies silently. It now prompts (`AlertDialog`, same shape as Add Purchase Bill's
     company-switch confirm): **Keep current rates** (apply the new customer, leave every
     line's Rate untouched), **Recalculate rates** (apply the new customer, then re-run
     the rate-history lookup for every filled line and re-prefill Rate from it), or
     **Cancel** (revert the picker to the original customer via the same
     force-remount-via-`key` trick `AddPurchaseBill.tsx` already uses for its company
     combobox). Quick-adding a brand-new customer goes through the same prompt.
- **Why:** client feedback after trying the page — locking item entry avoids a state
  where rate prefill silently can't happen; the switch-customer prompt avoids silently
  leaving stale, wrong-customer rates in place (or silently discarding rates the user may
  have already hand-adjusted) when the customer changes mid-order.

### 2026-09-26 — Item stock: derived from purchases minus sales, not a new table
- **Decision:** Show current on-hand stock per item — total purchased
  (`tax_qty + d_qty` across `purchase_bill_items`) minus total sold (`qty` across
  `sales_order_items`) — on Add Order's line-items table and as a new column on the Items
  master. Computed as a **correlated-subquery addition to the existing `itemSelect`**
  query (`internal/db/items.go`), not a new table or a separate lookup call — every
  existing caller of `ListItems`/`ListItemsByCompany` gets `Item.Stock` for free, so
  Add Order's already-cached item list needs no extra round trip when a line's item is
  picked. Same "derive it, don't store/duplicate it" reasoning as rate history and every
  calculated bill column in this app.
- **No over-sell validation** — Qty greater than Stock is allowed and not flagged; the
  client asked to *see* stock, not to be blocked by it.
- **Add Order re-fetches its cached item list after a successful save**, so Stock stays
  current if the same item is used again later in the same session (e.g. a second order
  right after).
- **`AddItem`/`UpdateItem` leave `Stock` at its zero value** in their returned struct —
  the same existing pattern already used for `CompanyName` there ("callers re-list to
  refresh"); a brand-new item has no history yet regardless.

### 2026-09-27 — View/Edit Orders: mirror View/Edit Bills exactly, extend AddOrder in place
- **Decision:** The last deferred piece of the Order Book — client asked for "similar
  conventions as View/Edit Bills." Built `SavedOrders.tsx` as a near-verbatim structural
  copy of `SavedBills.tsx` (list/search/date-range-filter/sort → read-only detail →
  Edit/Delete), and gave `AddOrder.tsx` an edit mode the same way `AddPurchaseBill.tsx`
  already serves both add and edit from one component — not a new/separate editor file.
  Backend gained `ListSalesOrders`/`GetSalesOrder`/`UpdateSalesOrder`/`DeleteSalesOrder`,
  each a direct structural mirror of `purchase_bills.go`'s equivalent.
- **Customer prefill in edit mode uses a freshly-fetched full customer list, not a
  partial reconstruction** — `AddPurchaseBill.tsx` gets away with
  `{id, name} as db.Company` for its Company prefill because `Company` genuinely only has
  those two fields; `Customer` has nine, and `CustomerCombobox` dereferences `.nickName`/
  `.city` directly in its filter/label logic, so a partial cast there would throw the
  first time the combobox rendered. Caught this before it shipped by tracing exactly what
  `CustomerCombobox` touches, not just following the Purchase Bill pattern blindly.
- **Rate history is fetched but rates are not re-prefilled when loading for edit** — the
  info button should work immediately on an existing order, but editing an order should
  show what was actually charged, not silently overwrite it with today's latest rate the
  way a *new* line's selection does.
- **No Stock column on the order detail view** — Stock is a live figure meant to help
  decide how much to order *now*; it's not a fact about an order already placed, so it
  doesn't belong on a historical record the way Pack Size/GST %/HSN/Rate/Qty do.
- **No order-number column on the list** (matches the earlier "no order number for v1"
  decision) — Customer/Date/Qty/Final Amount only.
- **Nothing extra needed for Stock/rate-history correctness after an edit or delete** —
  both are computed live from `sales_order_items` at read time, so changing or removing an
  order is automatically reflected everywhere else that reads them.
- **Nav icon `ClipboardList`** for View/Edit Orders — deliberately distinct from Add
  Order's `ShoppingCart` and View/Edit Bills' `FileText`, so the nav bar doesn't show two
  identical icons for two different things.

### 2026-09-27 — Post-ship v0.6.0 patch: five small client-reported fixes
- **`ItemCombobox` keyed dropdown rows by `name · packSize` instead of `item.id`.** Client
  renamed a Prayagh item to match Sapna's naming and two different items (different
  companies) ended up with an identical name+pack-size; React's reconciliation broke on
  the duplicate key and left a phantom duplicate row in the Add Order item search. Keying
  by `id` (the actual unique identity) fixes it regardless of what two items are named.
  **Lesson: never key a list by a field that isn't guaranteed unique, even if it "usually"
  is** — this bites only when data collides, which the master's own unique constraint
  didn't protect against here (constraint is per-company; nothing stops two *different*
  companies from having identically-named items).
- **Purchase Summary Excel export:** quantity columns (Pack Size, Tax Qty, D Qty,
  including their Totals-row cells) now format as `0` (whole numbers, no decimals) instead
  of `0.00` — matches the app's own `fmtQty` convention (quantities are always whole in
  this business) and was purely a leftover inconsistency in the report styling, not a data
  issue. **GST % is now a real Excel Percentage cell** — written as the fraction
  (`gstPercent / 100`) with format `0%`, not the raw number with `0.00`; previously it
  displayed as a plain number ("5.00") with no `%` and 2 decimals it never needed (GST
  slabs are whole percentages in this business's real data).
- **Add Order's `ItemCombobox` widened (`w-56` → `w-72` via a new `className` override
  prop) and its dropdown row goes two-line when `showCompany` is set:** name + pack size
  together on line 1 (name truncates only if it still doesn't fit), company name alone on
  line 2. Plain truncating everything onto one line (tried first) hid the item name behind
  an ellipsis too eagerly; two lines gives the name room while still keeping the company
  legible instead of squeezed off to the side.
- **`StateCombobox` didn't save manually-typed text at all** — `onChange` only updated the
  input's own local `query` state; the parent's `state` field (and therefore
  `AddCustomer`/`UpdateCustomer`) only ever heard about a value via `onSelect`, which fired
  solely on clicking a dropdown suggestion. Typing a state and never picking a suggestion
  meant nothing was ever passed up, so nothing saved. Fixed by calling `onSelect` on every
  keystroke too — safe here specifically because State is a plain string column, not an FK
  like Company/Item, so free text is a perfectly valid value, unlike those comboboxes.
- **`TopNav` header used a fixed `h-14`** while its `nav` wraps (`flex flex-wrap`) once the
  window is too narrow for all links on one line. On wrap, the two-row nav grew taller
  than the header's fixed box, so the wrapped row spilled past the header's own
  bottom edge with no breathing room before the border. Changed to `min-h-14 flex-wrap` +
  `py-2` so the header grows to fit however many rows the nav wraps to, with equal padding
  top and bottom — single-line (normal window width) layout is unchanged since `min-h-14`
  still equals the old fixed height there.
- All five verified: DB queried directly for the item-key bug (confirmed the DB itself had
  no duplicate rows — 3 genuinely distinct items, purely a frontend rendering bug); the
  Excel fixes verified by generating a real workbook and inspecting `styles.xml`/the sheet
  XML directly (confirmed `0`/`0%` number formats and the `0.05`-style fraction value)
  rather than eyeballing a screenshot. `go build/vet/test` ✅, `npm run build` ✅.

### 2026-09-27 — Order delivered status: reversible toggle, excluded from `UpdateSalesOrder`
- **Decision:** New `sales_orders.delivered` column (migration id 8, `INTEGER NOT NULL
  DEFAULT 0`), written only through a new targeted `SetSalesOrderDelivered(id, delivered)`
  (single-column `UPDATE`, returns the refreshed row) — never through `UpdateSalesOrder`,
  whose SET clause deliberately stays `customer_id = ?, date = ?` only. Delivery status is
  a **reversible toggle** (client confirmed), not a one-way mark: the same button flips
  either direction, both in the `/orders` list row and on the order's edit page.
- **Why:** `AddOrder.tsx`'s Save flow builds its order payload as a plain object cast
  `as db.SalesOrder` that never sets `delivered` — if `UpdateSalesOrder` included that
  column in its SET clause, any content-only edit-and-save (e.g. just changing the Date)
  would silently reset delivered back to `false`, since the frontend has no reason to
  round-trip a field it isn't editing. Excluding the column from that statement entirely
  makes the reset structurally impossible rather than relying on frontend discipline. A
  reversible single control (vs. two conditional one-way actions) was simpler to reason
  about and matches how a status flip is conceptually one thing, not two.
- **Alternatives:** Route the delivered flag through `UpdateSalesOrder` and have the
  frontend always include the current value in its save payload — rejected: an extra
  footgun for every future edit-flow change, for no benefit over a dedicated endpoint that
  already existed as a clean pattern (`SetSalesOrderDelivered` mirrors how status-only
  writes are kept separate from whole-row overwrites elsewhere in this codebase). One-way
  "mark delivered" only (no undo) — rejected per client's explicit ask for reversibility.
- This is the first boolean column in the schema (`modernc.org/sqlite` maps Go `bool` ↔
  `INTEGER` transparently, no manual conversion needed) and the first use of shadcn
  `Switch`/`Badge` components in this codebase — both added via
  `npx shadcn@latest add switch badge`, then had their generated `cn` import corrected
  from the CLI's newer `"cn"` package convention to this project's existing
  `@/lib/utils` import (kept the extra `cn` npm dependency out of `package.json`, matching
  every other `ui/` component here).

### 2026-09-27 — Bug: leaving an edit form via nav left stale data on the "new" form
- **Found while testing** the delivered-status feature above: edit an order, click "Add
  Order" in the top nav, confirm "Discard changes" — the resulting `/orders/new` page
  showed the *edited order's* data (customer, date, lines) instead of a blank form.
- **Root cause:** `/orders/new` and `/orders/:id/edit` render the same `<AddOrder/>`
  element at the same position in the route tree, so React Router reuses the existing
  component instance across that navigation rather than remounting it — only the `id`
  URL param (and therefore `editId`) changes. The edit-mode prefill effect only ever
  writes to form state `if (editId != null)`; there was no corresponding branch to clear
  it back to blank when `editId` becomes `null` again, so whatever the edit form last held
  just stayed in state, and the now-unmatched edit-mode effect had nothing to overwrite it
  with. Same shape of bug confirmed in `AddPurchaseBill.tsx` (`/purchase-bills/new` +
  `/purchase-bills/:id/edit` sharing one component the same way) and fixed there too.
- **Fix:** added a second effect, `if (editId != null) return;` else reset every
  form-owned field (header + lines + counters) to its blank-form initial value, keyed on
  `[editId]` — mirrors the existing edit-mode effect's shape but for the opposite branch.
  Runs harmlessly on the normal "new" mount too (state's already blank there).
- **Alternatives:** key the `<Route>` element on `id ?? 'new'` to force a full remount
  instead — rejected: correct, but throws away the cheap in-place reset for a full
  unmount/remount that re-runs the customers/items/companies cache-fetch effect
  unnecessarily on every add↔edit transition, for no behavioral benefit over an explicit
  reset.

### 2026-09-28 — Order sharing: copy-to-clipboard image only, no WhatsApp Business API / wa.me
- **Decision:** "Copy Order Image" (order detail view) renders the order to a PNG and
  copies it to the clipboard for the user to paste into WhatsApp themselves. The app
  never opens WhatsApp, builds a `wa.me` link, or sends anything on the user's behalf.
- **Why:** researched the actual options first. WhatsApp's Business Cloud API can send
  files programmatically, but needs Meta business verification, a live server/webhook,
  and — from Oct 2026 — per-message cost even for ordinary service replies; all wrong
  for a single-user, local-only, no-server app (see the 2026-06-04 architecture
  decisions above). A `wa.me` deep link, the only other option, can pre-fill *text* and
  open a chat but categorically cannot attach a file — there is no way, official or
  otherwise, to auto-attach an image to a WhatsApp chat. Once file-attachment has to be
  manual either way, opening WhatsApp automatically added complexity (phone-number
  formatting, `BrowserOpenURL`, a text-message builder) for no real benefit over the
  client's own preference: one button, image on the clipboard, they paste it themselves.
- **Alternatives:** also open a `wa.me` chat with a pre-filled itemized text backup —
  designed and ready to add later, but dropped for v1 per the client's explicit ask for
  "just a button... copies the image onto clipboard." WhatsApp Business API — rejected
  outright, wrong fit as above. Unofficial WhatsApp Web automation (driving
  web.whatsapp.com headlessly) — rejected without building: violates WhatsApp's ToS and
  risks the number being banned, inappropriate for a legitimate business tool.
- **Pack-type column omitted**: the client's reference image had a "Pack" column
  (PB/Jar/Cont/Box) separate from the numeric pack size — that packaging-type category
  isn't tracked anywhere on the Item master today, so the shared image only shows
  Qty/Item/Unit(pack size)/Rate/Amount. Adding a real Pack-type field is a bigger,
  separate change (migration + Items master form) — not done here.
- **Header format**: `{customer nickname or name} - {city}`, falling back to the full
  Name when NickName is blank (it's an optional field on Customer) — matches the
  client's reference image's "Amber Ji - Meerut" style. Required adding
  `CustomerNickName`/`CustomerCity` to `db.SalesOrder`, JOIN-populated exactly like the
  existing `CustomerName` (see DATA_MODEL).
- **Clipboard-first, Save-dialog fallback**: a single `image/png` `ClipboardItem` write
  (not multiple MIME types at once, where some WebView2 versions are known flaky) is
  well-supported behind a user gesture: tried first for the smoothest UX (no dialog at
  all), and only falls back to the app's existing native-Save-dialog pattern
  (`SaveOrderShareImage`, mirrors `ExportPurchaseSummary`) if the clipboard write throws.

### 2026-09-28 — Order Download Excel/PDF: gopdf over go-pdf/fpdf, bundled font, real bug found
- **Decision:** Added `github.com/signintech/gopdf` (new dependency) for `WriteOrderPDF`
  and a `WriteOrderExcel` in `internal/reports/order_export.go`, both styled to match
  `ShareableOrderImage.tsx`'s customer-facing look (client's explicit choice — see the
  Copy Order Image entry above) rather than `purchase_summary.go`'s plainer convention.
- **Why gopdf, not go-pdf/fpdf**: `go-pdf/fpdf` (the natural "successor" to the classic
  `jung-kurt/gofpdf`) is archived and now lives on Codeberg, not GitHub — extra friction
  for a dependency this app will carry long-term. `signintech/gopdf` is pure Go, MIT,
  actively maintained on GitHub, and its `CellWithOption`/`RectFromUpperLeftWithStyle`
  primitives support exactly what this layout needs (per-cell fill + border + aligned
  text). Its higher-level `NewTableLayout`/`AddColumn` convenience API was evaluated and
  rejected — it can't represent a merged/spanning header cell and skips per-cell borders
  on header rows, so the actual writer hand-draws every cell instead.
- **Real bug, found before shipping**: gopdf shares its PDF color operator between
  `SetFillColor` (cell backgrounds) and glyph fill color — without an explicit
  `pdf.SetTextColor(0, 0, 0)` called once up front, text silently renders in whatever
  color a background fill last used (invisible yellow-on-yellow after the first header
  cell). Caught by generating and visually inspecting real output before considering the
  feature done, not by reading the library's docs alone. `WriteOrderPDF` calls
  `SetTextColor` once, before any drawing.
- **Bundled font**: gopdf has no built-in fonts (unlike classic `gofpdf`'s Helvetica) —
  every glyph needs an embedded TTF. Bundled static (non-variable — gopdf can't read a
  variable font's weight axis) Nunito Regular + Bold TTFs from Google Fonts (SIL OFL,
  freely embeddable) into `internal/reports/fonts/`, embedded via `go:embed` into
  `[]byte`. Both weights are registered under one family name (`AddTTFFontData` for
  Regular, `AddTTFFontDataWithOption(..., TtfOption{Style: Bold})` for Bold) — gopdf has
  no synthetic-bold flag, true bold needs a real bold font file. Verified the embedded
  font actually covers accented Latin characters (tested against "Éclair 1/- PB", a real
  item name from the seeded test data) before considering this done, not assumed.
- **Known limitation, accepted rather than solved**: Excel's `#,##0.00` custom number
  format only supports Western 3-digit grouping — there's no standard Excel format code
  for Indian digit grouping (1,24,555 vs 124,555). The PDF and the WhatsApp image both
  show correct Indian grouping (computed as plain text in Go/JS, not through a
  spreadsheet engine), so only the Excel export's totals look different. This matches
  the pre-existing Purchase Summary Excel export's same limitation — not a regression,
  not fixed here, would need a hand-rolled digit-grouping hack in the number format
  string to change.

### 2026-09-28 — Custom pack size: two order lines, on-screen stays formula-driven, export re-groups
- **Decision:** a line's Pack Size on Add/Edit Order is now editable (was read-only,
  always the item's master value). To record that one carton in a larger order is
  physically packed differently (client's example: standard 20, 10 cartons ordered, 1 of
  them actually 18), add the item as a **second line** with its own qty and edited pack
  size — not a new "split this line" UI mechanism. `sales_order_items.custom_pack_size`
  (migration id 9, `0` = no override) is written whenever a line's entered pack size
  differs from the item's master value.
- **Why two lines, not one line with a blended formula**: worked through the client's
  own reference image and follow-up example multiple ways before settling this — see the
  full math trace in this session's transcript. The two-line model means
  `calcOrderLine`'s formula is **never changed**; each line already computes its own true
  amount from whatever pack size it holds, so on-screen totals (Add/Edit Order, Order
  detail, the orders list) are correct automatically, with zero new branching in a
  formula this codebase's docs already call "the single source of truth." It also needs
  no new data-entry mechanism, since the app already allows the same item on multiple
  lines with no dedup (confirmed before building anything). The alternative (one line,
  qty stays as the total, a separate "custom pack size" field represents exactly one
  deviating carton, `calcOrderLine` gains a `(qty-1)×standard + 1×custom` special case)
  was rejected — client confirmed the two-line model directly against a worked example.
- **Export-only re-grouping**: `lib/salesOrder.ts`'s `buildOrderExportGroups` groups
  lines by `(itemId, rate)` into one row at the item's standard pack size (gross) plus a
  `"Less: N unit — Item Name"` (or `"Add: ..."` for a larger-than-standard custom size)
  per custom-pack-size line, and a final net Total — reproducing the client's reference
  image exactly. This logic exists in exactly one place and backs all three exports
  (image, Excel, PDF) — Go (`internal/reports/order_export.go`) does no math, only
  layout, same convention as the rest of this package. Rows sharing an item but **not**
  the same rate deliberately don't merge (kept simple — a rare edge case, and each
  such line still renders correctly, just as its own row).
- **Stock unaffected**: confirmed directly with the client — stock is tracked at the
  carton level (qty), not units-within-cartons, so the existing purchased-minus-sold
  stock derivation needed zero changes.

### 2026-10-06 — Delivery is irreversible and numbered (supersedes 2026-09-27's reversible toggle)
- **Decision:** Marking a sales order delivered is now **one-way**, and each delivered order
  gets a **sequential delivery number** (first = 1). Stored as a new
  `sales_orders.delivery_number` column (migration id 10, `INTEGER NOT NULL DEFAULT 0`,
  backfilled for already-delivered rows by id 11) — **not** a separate `delivered_orders`
  table. `delivery_number > 0` is the sole source of truth for delivery status; the old
  `delivered` boolean is kept and written in step with it, but never read. Once delivered,
  an order is frozen apart from **Qty and Rate** — no line add/remove, no item swap, no
  pack-size change, no customer or date change — and the `/orders` "Delivered only" toggle
  became **exclusive** (on = delivered only, off = undelivered only) rather than
  "also include delivered". Marking is **confirmed with an `AlertDialog`**, the way deleting
  already was. Deleting a delivered order is still allowed (client's call).
- **Why:** The client changed their mind about reversibility — a delivered order has
  physically gone out, so it's a fact, not a status, and the number is how they refer to it.
  **A column over a table:** moving delivered rows into a second table would be a
  data-relocating migration against the client's real data (which DATA_MODEL's policy says
  to avoid and flag), it doesn't fit the migration runner's one-statement-per-id shape, and
  it would force a `UNION` into every derived read — item stock (`itemSelect`, which runs on
  every item listing) and the `DeleteCustomer` guard. It also cuts against two existing
  decisions that rejected extra tables for derived data (item stock, rate history). A
  defaulted column is purely additive: it applies itself to the client's database with zero
  data loss and nothing for them to do. **Keeping `delivered`:** dropping a column is a
  breaking change, and the column has a real use — the in-app updater keeps one generation
  of rollback, so a client who reverts to a v0.7 build still reads it and sees correct
  status. Writing both in one statement makes divergence structurally impossible rather than
  merely unlikely.
- **Enforced in Go, not just the UI**, following the same principle as the original
  entry: `UpdateSalesOrder` reads `delivery_number` as the first statement in its
  transaction and refuses a delivered order outright, so its whole-row overwrite and
  `DELETE FROM sales_order_items` can't reach one even from a stale frontend. The narrow
  `UpdateDeliveredSalesOrder` validates customer/date/line-count/item/pack-size against the
  stored rows, then issues a targeted per-line `UPDATE ... SET rate, qty`. Line rows are
  matched positionally against ids read back inside the function, so `SalesOrderItem` gains
  no `ID` field and the frontend is never trusted to round-trip row ids.
- **Numbering is `MAX(delivery_number) + 1`**, allocated in the same statement as the mark
  (`WHERE id = ? AND delivery_number = 0` — the irreversibility guard lives in SQL). Gaps
  are permanent: if the last number was 9 and 8's order was deleted, the next is 10, never
  8. The one accepted wrinkle is that deleting the *highest*-numbered order frees its number
  for reuse; a counter table would prevent it, but the number is in-app only (deliberately
  absent from the WhatsApp image / Excel / PDF exports) and deleting a delivered order is
  rare. Hence no UNIQUE index on the column — it would hard-fail that legitimate reuse.
- **Alternatives:** A `delivered_orders` table, as originally floated — rejected for the
  reasons above. Making a double-mark a silent no-op — rejected in favour of an error, since
  the only way to reach it is a stale view, which is worth surfacing. A dual-mode
  `UpdateSalesOrder` that branches internally — rejected: two genuinely different contracts
  deserve two named functions, and the delivered path stays greppable.
- **Rollback asymmetry, for the record:** an older `.exe` can set `delivered = 0` while
  `delivery_number` stays > 0. Coming back to the new build, the order still reads as
  delivered with its original number — the correct outcome, since the number is the truth.
- First sales-order tests in the codebase (`internal/db/sales_orders_test.go`), including
  one that pins the accepted number-reuse behaviour so it can't be "fixed" by accident, and
  one that runs migration 11's statement verbatim against rows in the pre-migration shape.
  `go build/vet/test` ✅, `npm run build` ✅, and the whole flow exercised in `wails dev`
  against a copy of the real dev database — the pre-existing delivered order backfilled to
  #1, two more marked to #2 and #3, the lockdown and the confirm dialogs verified on screen,
  and a delivered order's Qty/Rate edit confirmed to leave the `sales_order_items` row ids
  untouched (i.e. a targeted update, not a delete-and-reinsert).

### 2026-10-06 — UI density pass: strip chrome, keep control sizing
- **Decision:** Removed redundant layout chrome app-wide and tightened container padding,
  while leaving **font size, input/button heights and table row heights untouched**. Four
  rules, now written into `docs/UI.md` as the standard for new screens: (1) no page `<h1>` +
  subtitle where the top nav already names the page; (2) no `CardHeader` over a form or table
  that speaks for itself — keep one only where it carries record, section or tile identity;
  (3) record counts move into the toolbar beside the search box; (4) a field `<Label>` goes
  `sr-only` only when the placeholder already names the field, and only if every field in
  that row loses its label too. Shared defaults changed once in `ui/card.tsx`
  (`py-6`/`gap-6`/`px-6` → `py-4`/`gap-4`/`px-4`), `App.tsx`'s `<main>` (`py-8`→`py-4`), page
  roots (`space-y-6`→`space-y-4`) and empty states (`py-16`/`py-12`→`py-10`).
- **Why:** Client feedback that the UI "uses too much space" and that labels like "Line
  items" over an obvious table are self-explanatory. Measured on a 1470x801 window, the first
  data row started at 681px on Customers (3 rows visible) and 489px on Items (6 rows) — almost
  all of it chrome. After: 481px/6 rows and 289px/10 rows; View/Edit Orders went 289px→181px,
  4 rows→12. Roughly +67% content on screen.
- **Alternatives:** Shrinking rows and controls as well (rows 49→37, inputs 36→32, base font
  14→13px) — **declined by the client**, who reads the app at arm's length. This caps the win:
  at a 49px row height, ~10 rows on Items is the ceiling, and 15 is arithmetically impossible
  even with the Add card deleted entirely. Don't relitigate without asking. Also considered
  moving the Items/Companies/Customers "Add" forms into dialogs behind an Add button — that
  would have taken Customers to ~13 rows, but the client preferred keeping them inline.
- **Kept deliberately:** the two edit-mode headings ("Edit order" / "Edit purchase bill",
  shrunk to `text-base`) — the nav says "Add Order"/"Add Purchase Bill" in edit mode too, so
  they're the only signal you're changing an existing record, not creating one. Also the
  `CardHeader`s on the order/bill detail views, Reports' tile, and Settings' sections.
- **Behaviour facts rescued from deleted descriptions** and re-placed inline next to the
  Add/Save button as `text-xs text-muted-foreground`: "Rate prefills from this customer's last
  order for the item, if any." (Add Order) and "Only Name and City are required." (Customers).
  "Calculated columns update automatically." (Add Purchase Bill) was genuinely redundant and
  was just dropped.
- **Bug found and fixed in passing:** Items/Companies/Customers each wrote their list-card
  header as `CardHeader className="flex-row items-center justify-between gap-4 space-y-0"`,
  intending the title and search box to share a row. `flex-row` does **not** set
  `display: flex`, and `CardHeader`'s own `grid` class won — so the element stayed a grid with
  `grid-template-rows: 16px 36px` and the two **stacked**, costing 32px each and looking
  unintentional. (`space-y-0` was also a dead Tailwind-v3 leftover.) Now `flex`. Worth
  remembering: `CardHeader` is a grid, so `flex-row` alone does nothing to it.
- `sr-only` was chosen over `aria-label` for the hidden labels because `CompanyCombobox` takes
  only `id` and `ItemCombobox` takes neither, so an `aria-label` would silently not reach them;
  `sr-only` is `position: absolute`, so it also drops out of the grid and the wrapper's `gap-2`
  collapses — layout-neutral, and click-to-focus still works.
- Verified by re-measuring every list page in the running app (not by eye), plus a visual walk
  of all 10 routes, both detail views and the delivered-order edit lockdown; the Dashboard's
  centered text stays exactly centered and the unsaved-changes guard still fires.
  `npm run build` ✅.

### 2026-10-07 — Stock Report / Order Report: date math stays in the frontend, not SQL
- **Decision:** The new Stock Report's "as of date" cutoff and the new Order Report's date
  range filter are both computed entirely in React (`Reports.tsx`'s `computeStockRows`/
  `inRange`), from data already returned by the existing `ListItems()`/`ListPurchaseBills()`/
  `ListSalesOrders()` bindings — no new Go query, no SQL `WHERE date <= ?`.
- **Why:** `purchase_bills.date`/`sales_orders.date` are free-text `dd-mmm-yy` (or legacy
  `dd-mmm-yyyy`) strings, not real SQL dates, and are never safely comparable in SQL — every
  existing date filter in this app (View/Edit Bills, View/Edit Orders, Purchase Summary)
  already does this same parse-and-compare in the frontend via `@/lib/date`'s `parseDate`.
  Stock-as-of-date math follows the same convention: sum `taxQty+dQty`/`qty` from the raw
  bill/order lines up to the cutoff, in JS, per item — mirroring the live "today" stock
  formula in `items.go`'s `itemSelect`, just re-derived per arbitrary date.
- **Alternatives:** A Go-side date parser + a `StockAsOf(date)`/`ListOrdersFiltered(...)` DB
  query — rejected: would need a brand-new Go dd-mmm-yy/legacy parser (none exists beyond one
  single-format helper in `purchase_summary.go`'s `dateValue`), duplicating logic that already
  lives in `@/lib/date`, for a single-user local app where the full bill/order lists are small.

### 2026-10-07 — Order Report delivery filter: new `Select` primitive, not the existing `Switch`
- **Decision:** Added `frontend/src/components/ui/select.tsx` (via `npx shadcn@latest add
  select`) for the Order Report's tri-state **All / Delivered only / Pending only** filter,
  rather than reusing `SavedOrders.tsx`'s boolean "Delivered only" `Switch`.
- **Why:** The `Switch` is structurally binary (exclusive delivered-or-pending, no "both"
  state) — it can't express "All," which the client explicitly asked this report to support.
  Zero new npm dependency: the project already depends on the unified `radix-ui` package that
  bundles `Select`, same as `switch.tsx`/`popover.tsx`. (The generated file imported `cn` from
  a stray `cn` npm package instead of `@/lib/utils` — fixed to match every other `ui/*`
  component, and the accidental `"cn": "^0.4.0"` dependency it added to `package.json` was
  removed.)

### 2026-10-07 — Stock Report's as-of-date picker stays inline, not a new shared component
- **Decision:** The Stock Report's single-date input (text + calendar-icon popover, mirroring
  the dd-mmm-yy pattern already duplicated inline in `AddOrder.tsx`/`AddPurchaseBill.tsx`) is
  built directly inside `Reports.tsx`, not extracted into a new `DateInput`-style component.
- **Why:** There is exactly one consumer today. Per the project's "don't design for
  hypothetical future requirements" convention, extraction is deferred until a second
  single-date picker actually shows up — revisit then.

### 2026-10-12 — Report exports: center-align Date/Bill No./HSN/Pack Size/Qty/GST % columns
- **Decision:** Across all three `/reports` exports (`internal/reports/purchase_summary.go`,
  `stock_report.go`, `order_report.go`), the **Date**, **Bill No.**, **HSN**, **Pack Size**,
  quantity columns (**Tax Qty**/**D Qty**/**Qty**, and Stock Report's **Stock**), and
  **GST %** columns are now center-aligned — in both the header row and the data rows, and
  in the Totals row where one of these columns is totaled (Tax Qty/D Qty in Purchase
  Summary, Qty in Order Report). Money columns and free-text columns (Company/Item/
  Customer/City/Remarks) are unchanged (left for text, right/general for money).
- **Why:** Client ask, for a cleaner, more scannable look on these short, label-like
  values. A shared `center` alignment value and a `centerHeaderCells` helper (both in
  `purchase_summary.go`, reused by the other two files — same package) apply it, since a
  header cell's own explicit style always overrides the column-level style and so needs
  the same alignment re-applied separately.
- **Scope calls:** Stock Report's "Stock" column counts as a quantity column and is
  centered too, even though its header literally reads "Stock" not "Qty" — same category
  as the other quantity figures. Order Report's **Delivery #** and **Delivered?** columns
  are deliberately left uncentered — the ask named "bill number" specifically (Purchase
  Summary only), and Delivery # is a different kind of identifier (assigned sequentially on
  delivery, not a document number), so it wasn't swept in by analogy.

### 2026-10-12 — Single instance: use Wails' built-in `SingleInstanceLock`, not custom IPC
- **Decision:** If the client double-launches the `.exe` while it's already running, the
  existing window is brought to the front instead of opening a second instance. Implemented
  entirely via `options.App.SingleInstanceLock` (`main.go`) — `UniqueId:
  "gopal-v2-single-instance"` plus `OnSecondInstanceLaunch: func(_) {
  runtime.WindowShow(app.ctx) }`. No custom mutex/named-pipe/lock-file code was written.
- **Why:** Wails v2.16.0 (already the pinned version) ships this per-platform already — a
  named mutex + hidden `WM_COPYDATA` window on Windows, a flock'd lock file on macOS, their
  own mechanism on Linux — the second process detects the existing instance, forwards its
  launch args, and exits before ever showing a window; the first instance's
  `OnSecondInstanceLaunch` fires and `runtime.WindowShow` un-minimizes/focuses it
  (confirmed by reading the Windows frontend's `ShowWindow()`). Verified end-to-end on this
  Mac (same `SingleInstanceLock` wiring, different per-platform detection code): launching
  `gopal-v2.app` twice left exactly one process running both times.
- **Must-know:** `UniqueId` has to stay the same string across every future release — it's
  what lets different versions of the app recognize each other as "the same instance" (a
  Windows mutex name / lock file name derived from it). Don't change it without a reason.
- **Not separately verified:** the Windows-specific mutex/`WM_COPYDATA` code path itself —
  this dev machine is macOS, so only the macOS lock-file implementation of the same
  `SingleInstanceLock` option was exercised directly. Worth a quick real check on the
  client's machine after the next release.

### 2026-10-12 — Order export filename, and delivery overwrites the order's date
- **Decision (export filename):** Downloading an order's Excel/PDF from its detail view now
  defaults to `{delivery no. or order id, 3-digit padded} {customer nickname} {date}.{ext}`
  (e.g. `028 Suresh 15-Oct-26.xlsx`) instead of `Order-{id}.xlsx`/`.pdf` — built by the new
  `orderExportFilename` in `lib/salesOrder.ts`. The free-text nickname has
  `\/:*?"<>|` stripped (Windows forbids them in filenames); no other sanitization, since
  this is only ever a *default* name in a native Save dialog the user can still edit.
- **Decision (delivery date):** `MarkSalesOrderDelivered` now also overwrites the order's
  `date` to the day it's actually marked delivered, not the day it was originally placed.
  `Date` joins **Qty**/**Rate** as the fields a delivered order still allows editing
  (`UpdateDeliveredSalesOrder`) — previously Date was frozen alongside Customer/line
  shape/items. Client ask: the date on record should reflect when goods actually went out,
  and a wrong delivery date should be correctable without needing an un-mark (which still
  doesn't exist — delivery stays one-way).
- **Known consequence, accepted:** `sales_orders.date` isn't just a display field — Stock
  Report's "as of date" cutoff, Order Report's date-range filter, the `/orders` list's
  sort, and Rate History's displayed date all key off it (`Reports.tsx`'s
  `computeStockRows`/`inRange`). Stock is already decremented by an order's quantity the
  moment it's *placed*, delivered or not (`items.go`'s `itemSelect`). So once an order is
  delivered, its quantity stops counting toward stock-sold/report figures for any date
  between when it was placed and when it was delivered, and starts counting as of the
  delivery date instead — retroactively shifting any "as of a past date" report spanning
  that window. This was flagged up front, before implementing, rather than discovered
  later — a second "placed on" column was deliberately not added, since the ask was for the
  one `date` field to change in place.
- **Alternatives considered:** a separate `delivered_date` column, leaving `date` as the
  placed-on date — rejected, since it contradicts the explicit ask ("change the date of the
  order") and would need its own UI surface for no stated benefit.

### 2026-10-13 — Rate History generalized from per-customer to per-item, one shared dialog
- **Decision:** Widened `RateHistory(customerID, itemID)` → `ItemRateHistory(itemID)`
  (`internal/db/sales_orders.go`), dropping the `customer_id` filter and JOINing
  `customers` for name/city, so one call returns every customer who's ever bought an item
  — not just the one currently selected. `RateHistoryDialog` was generalized in place
  (same component, not a parallel one) to show City/Customer/Date/Rate with two
  independent "All"-capable filters (picking a City narrows the Customer dropdown to that
  city), and is now reused from three places: Add/Edit Order (existing entry point, now
  prefiltered-but-broadenable instead of hard-scoped), a new button on the Items master
  list (opens at All/All), and a new info button per line on the order detail view (opens
  prefiltered to that order's city/customer). Client ask, explicitly framed as "one common
  dialog" reused across pages, not three separate ones.
- **Why drop the old customer-scoped query entirely** (not keep both): nothing else needed
  it once all three call sites moved to the broader one, and this project avoids
  backwards-compat shims — "just change the code" (CLAUDE.md). `AddOrder.tsx`'s per-line
  `rateHistory` cache changed shape to match (full item history instead of one customer's
  slice); its Rate prefill and the customer-change "recalculate rates" flow both now
  filter that cache client-side instead of hitting the backend, which also simplified
  `recalculateRates` into a synchronous re-filter with no network round trip at all.
- **Fetch strategy split by page** (eager vs. lazy), not uniform: `AddOrder.tsx`'s
  edit-mode load and `OrderDetail`'s new button both eagerly fetch per line/distinct item
  on mount, since an order's line count is small and this makes the info button open
  instantly — mirrors the pattern `AddOrder.tsx`'s edit mode already used. The Items
  master list (~100 rows) instead fetches on click, since eagerly fetching rate history
  for every row on page load would be wasteful for a page that size; the clicked row's
  button disables the whole action group while its single fetch is in flight (same
  single-`busy`-state idiom `OrderDetail`'s export buttons already use elsewhere), and the
  dialog itself stays a fully-controlled, synchronous component (no `loading` prop) like
  every other dialog in this app — opened only once the fetch resolves.
- **One correctness edge case handled explicitly:** changing the City filter while a
  specific Customer is selected can orphan that Customer from the newly-narrowed dropdown
  (if they're not in that city) — the dialog resets Customer to "All" in that case, rather
  than leaving the `Select` pointed at a no-longer-listed id (which would render as
  nothing selected).
- **Title changed**: the dialog's title dropped "for {customerName}" (now just
  "Rate history — {itemName}") since Customer is a filter now, not a fixed subject — a
  visible, deliberate wording change alongside the new columns/filters, not an oversight.

### 2026-10-13 — Print Delivered Orders: delivery number for sort/title, shared drawOrderBlock
- **Decision (numbering):** the new `/reports` "Print Delivered Orders" PDF sorts its
  tables and labels each one "Order #N" using the order's **delivery number**, not its
  internal id. Confirmed directly with the client when the request was ambiguous ("print
  in sequence, 28 then 29 then 30") — delivery numbers are assigned in exact delivery
  order already (`MarkSalesOrderDelivered`'s `MAX(delivery_number)+1`), so they're the
  natural match for "sequence," whereas order ids can have gaps relative to a
  delivered-only subset and aren't guaranteed to run as cleanly.
- **Decision (shared drawing code):** `internal/reports/order_export.go`'s `WriteOrderPDF`
  was split so its table-drawing body is a reusable `drawOrderBlock(pdf, x0, y, title,
  header, rows, deductions, accent)` — `WriteOrderPDF` now just calls it once at the page
  margin (`title: ""`, `accent: &headerYellow`), byte-identical output to before. The new
  `WriteDeliveredOrdersPDF` calls the same function once per order, with `accent: nil` (no
  fill, per the client's explicit "we don't need to color it") and a horizontally-centered
  `x0`, packing tables down the page and starting a new page before any table that
  wouldn't fully fit — verified end-to-end with a 20-order test PDF (via `pypdf`, not
  shipped): strict sequential ordering across 4 pages, 5 tables/page, correct deduction/net
  Total rendering, and a precisely centered `x0` (523pt table on a 595pt A4 page → 36pt
  margins either side, confirmed via `gopdf.PageSizeA4.W`).
- **Decision (shared data shaping):** extracted `SavedOrders.tsx`'s private
  `toExportHeader`/`toExportRowsAndDeductions` into one exported `toOrderExportData` in
  `lib/salesOrder.ts` — the new report needs the identical header/rows/deductions shaping
  for potentially many orders, and this file is already the single source of truth for
  order-export presentation logic (`buildOrderExportGroups`, `customerShareLabel`).
- **Not done:** tables are never intentionally split across a page break — the only
  exception is the pre-existing single-huge-order fallback inside `drawOrderBlock` (a
  mid-table page break if one order alone is taller than a full page), which was already
  `WriteOrderPDF`'s behavior and is kept purely as a safety net, not a feature of this
  report.

### 2026-10-13 — Delivered-order selection by delivery no.; Excel zip; fitted PDF Item column
- **Decision:** (1) Print Delivered Orders and the new Export Delivered Orders (Excel)
  card select orders via a mode toggle — **By date** *or* **By delivery no.** — one at a
  time, not AND-ed. Delivery-no. From/To are type-or-pick comboboxes; **blank = open-ended**
  (From blank = first delivery no., To blank = last); a typed number that doesn't exist is
  a red error and disables Download. (2) The per-order Excel export bundles into one **zip**
  because the native save dialog picks a single path; each member is produced by the same
  layout code as the order view's Excel (`buildOrderExcel`) and named by `orderExportFilename`.
  (3) Delivered-orders PDF: title is `#N`; the Item column is sized once per PDF to the
  widest item name (never narrower than the merged header bar / deduction labels need,
  never wider than the old 260pt); tables stay page-centered. Single-order PDF unchanged.
- **Why:** client asks. A shared selector keeps both cards selecting identically.
- **Alternatives:** AND-ing date + number ranges (rejected: more UI, not asked for);
  per-table Item widths (rejected: tables on one page would misalign).

### 2026-10-13 — Stock Report: Quantity rename + rate/P&L/GST Value columns
- **Decision:** "Stock" column → **Quantity** (still a quantity column for formatting
  purposes). New columns **GST %** (item master), **Final Rate**, **Billing Rate**, **P&L**,
  **GST Value**. Final/Billing Rate come from the item's **latest purchase-bill line dated on
  or before the as-of date** (greatest date; tie → highest bill id; last line of that bill if
  the item repeats), computed with the shared `calcLine` — never stored.
  **P&L = Pack Size × Quantity × Final Rate.** **GST Value = Quantity × Billing Rate**,
  *literally as the client specified* — note this is the taxable value of the stock, not
  GST amount (that would also multiply by GST %/100). I flagged this and the user chose the
  literal formula; don't "correct" it without asking.
- **Why:** client ask. Computed in the frontend with the rest of the as-of-date math
  (see the 2026-10-07 date-math decision).
- **Alternatives:** Qty × Billing Rate × GST%/100 for GST Value (offered, declined).
- **Totals row (same day, follow-up):** the Stock Report gets a bold **Totals** row summing
  **Quantity, P&L and GST Value** (placed under the data, outside the autofilter so sorting
  can't move it); rates/pack sizes stay un-totaled. GST % is written as a fraction under a
  real `0%` format, matching Purchase Summary/Order Report. This supersedes the older "no
  Totals row" note in the 2026-10-07 Stock Report entries.
- **Column widths (same day):** the Stock Report's columns are sized to their data
  (`stockColWidths`: max of header+3 for the autofilter arrow, every data cell as Excel
  renders it, and the bold Totals cell, +2 padding) instead of the fixed 14/22 the other
  reports use. Scoped to the Stock Report per the ask; the other reports are unchanged.

### 2026-10-29 — Stock Report: delivered-only Quantity, "Quantity incl. Undelivered", negatives shown
- **Decision:** **Quantity** = purchased − **delivered** orders only. A new last column
  **Quantity incl. Undelivered** holds the old figure (purchased − all orders, delivered or
  not). Rows are hidden only when **both** quantities are 0; **negative** Quantity is now shown,
  with Final Rate / Billing Rate / P&L / GST Value left **blank** (no value on negative stock)
  and excluded from those Totals. Quantity and the new column's Totals sum every row.
- **Why:** client ask — the pending-order-adjusted figure is secondary; the headline stock is
  what has actually gone out. A delivered order's `date` is its delivery date, so the existing
  as-of cutoff applies unchanged.
- **Scope:** report only (`computeStockRows`, `stock_report.go`). Live item Stock on the Items
  master / Add Order (`itemSelect`) still counts all orders — not changed, not asked.
- **Alternatives:** hide when main Quantity is 0 (offered; user chose "both 0").

### 2026-10-29 — Item nickname for order exports; Less/Add label uses "×"
- **SUPERSEDED (same day) for the nickname part — see the "Tax Name" entry below.** The `×` label part still stands.
- **Decision:** `items.nick_name` (optional, `''` = none; migration 12). When set, it replaces the
  item name on the **order-detail** Copy Order Image, Excel and PDF only (`useNickname` flag on
  `buildOrderExportGroups`/`toOrderExportData`, passed `true` only from `SavedOrders.tsx` and the
  image component). Applies to grouped rows and Less/Add lines. **Not** used by Print Delivered
  Orders / delivered-orders zip, on-screen views, or reports — user chose that narrower scope;
  widening it is a one-line flag change per caller. Nickname is editable from the Items add form,
  Items table column, New Item dialog (Add Order / Purchase Bill) and Edit Item dialog; optional,
  so required-field rules are unchanged.
- **Label:** the Less/Add deduction line was `Less: 5 — Item`; now `Less: 5 × Item` (all renderers,
  incl. delivered-orders outputs, since the code is shared).
- **Why:** client wants different item names on customer-facing outputs; the dash looked odd.
- **Alternatives:** dropping the dash/colon entirely (offered, declined).

### 2026-10-29 — Item nickname → "Tax Name" (info-only); export usage removed
- **Decision:** the item nickname is no longer used in the order image/Excel/PDF — all of that wiring
  (`useNickname`, `SalesOrderItem.ItemNickName`, the extra JOIN column) is removed; exports show the real
  item name again. The field is renamed **Tax Name** (`items.tax_name`, Go `Item.TaxName`, JSON `taxName`),
  optional, and for now just **holds information**: editable on the Items add form, New Item dialog (Add
  Order / Purchase Bill) and Edit Item dialog, shown as a sortable column on the Items table. Nothing reads it.
- **Migration:** 12 (added `nick_name`) stays; **13** `RENAME COLUMN nick_name TO tax_name`. Done as a new step
  rather than editing 12 because 12 had already run on the dev DB.
- **Why:** client reconsidered — they want a place to record the tax-facing name, not to change customer output.
- **Kept:** `Less: 5 × Item` label change (separate ask).

### 2026-10-29 — Dashboard "Don't remind me": per-customer snooze in a new table
- **Decision:** a **Reminder** column on the lapsed-customers card; **Don't remind me** opens a
  controlled dialog ("for [15] [days|weeks|months]", default 15 days, Save disabled unless the
  number is an integer ≥ 1). Saving writes `customer_snoozes` (migration 14; one row per customer,
  upsert) and hides the customer until `snoozed_on + amount × unit`. Expiry is **derived on the
  frontend** (`snoozeEnd`), not stored — same date-math-in-the-frontend convention; months are
  calendar months clamped to month end. Snoozed customers are filtered **before** the top-10 cut,
  so the next customer fills the slot.
- **Assumed (not asked):** a new order does **not** cancel a snooze — it just runs out; no
  "view/undo snoozed" UI; expired rows are left in the table (replaced on re-snooze).
- **Why:** client asked for a way to stop being reminded about specific customers for a while.
- **Alternatives:** storing a computed `snoozed_until` (rejected: redundant, and the client
  described storing the date + duration); clearing a snooze when a new order arrives (not asked).

### 2026-10-29 — Frontend unit tests: Vitest for pure `src/lib` logic
- **Decision:** add `vitest` (dev dependency) and `npm test`. Pure frontend logic is tested in
  `src/lib/*.test.ts`: snooze end/filter (`lapsedCustomers`), Stock Report rows (`stockReport`),
  export grouping/deductions (`salesOrder`). `computeStockRows` moved out of `Reports.tsx` into
  `lib/stockReport.ts` (unchanged logic) so it can be imported without React.
- **Why:** much of the business math (stock, snooze, export grouping) lives in the frontend by design
  and was only checked live; live checks don't guard against regressions. Go already had tests.
- **Convention going forward:** new pure logic gets a test next to it; UI behaviour is still checked
  in the running app. No component/DOM tests (no jsdom) — not needed so far.

### 2026-10-29 — Item stock: two figures on the Items master and Add Order
- **Decision:** `db.Item` now carries **`StockDelivered`** (purchased − delivered orders) and
  **`StockInclUndelivered`** (purchased − all orders; the old single `Stock`, renamed). The Items
  master and Add Order each show both columns — **Stock** and **Stock incl. Undelivered** — matching
  the Stock Report's Quantity / Quantity incl. Undelivered. Supersedes the 2026-10-29 note that left
  live item Stock unchanged.
- **Why:** client wanted the same two figures everywhere stock appears, so the pages agree.
- **Notes:** still derived on read, no schema change; no over-sell validation (unchanged). Add Order's
  Totals row colSpan went 5 → 6 for the extra column.

### 2026-10-30 — Reports: on-screen "View" for each report (+ inline PDF preview)
- **Decision:** a **View** button on Purchase Summary, Stock Report, Order Report and Print Delivered
  Orders. The view is **in-page state** (`view` in `Reports`), not a route, so Back returns with the
  filters/as-of date/open row intact and nothing needs serializing into the URL. Tables mirror the Excel
  exports header-for-header and total-for-total via `lib/reportColumns.ts` (the Go writers stay the
  layout authority for files; a Vitest test pins the header lists so the two can't drift silently).
  Same rows as the download, so no math is re-derived. No sorting/filters inside the view.
- **PDF preview:** Go `PreviewDeliveredOrdersPDF` renders the same PDF to a temp file and returns it
  base64; the frontend shows it in an `<iframe>` through a Blob URL (no PDF library). Export Delivered
  Orders (zip) deliberately has no view.
- **Risk:** the iframe relies on the webview's built-in PDF viewer. Verified in Chrome; **not verified in
  the Windows WebView2 / macOS WKWebView desktop windows**. If it renders blank there, drop the preview
  and keep Download only (the rest of the feature is independent of it).
- **Why:** client wanted to see the reports in the app, not only download them.
- **Follow-up (2026-10-30):** the "Saved to …"/error lines under each report now clear on the next click or
  keypress anywhere on `/reports` (document-level capture listener), instead of lingering until reload.
  Chosen over clearing per state change because it also covers "I clicked something else" with no state
  change; a download sets its message after the save resolves, so it survives its own click.

### 2026-10-30 — Automatic daily database backups (boot-time, 30 kept)
- **Decision:** on every boot (and after switching database or changing the backup folder) the app applies
  the client's rule using the **system date**: if no backup named for **yesterday (N−1)** exists, copy the
  database now and name the copy N−1 — the DB at the first boot of day N holds everything up to the end of
  N−1. Later boots the same day are no-ops. After each run, only the **newest 30** backups are kept
  (count-based, by the date in the name); files not matching `inventory-backup-YYYY-MM-DD.db` are never
  touched. Days the app wasn't opened leave no file (no gap-filling) — the next boot just writes one for
  its own N−1.
- **How:** `internal/backup` uses SQLite's `VACUUM INTO` (consistent snapshot while the DB is open — a raw
  file copy could catch it mid-write), to `<name>.tmp` then rename, so a crash never leaves a believable-
  but-truncated backup. ISO dates in file names so they sort and parse unambiguously (the UI still shows
  dd-mmm-yy). Default folder `DB backup` beside the database file (`backup.ResolveDir`); override in
  Settings → Backups (`config.json` `backupDir`).
- **Failures never block the app:** logged, kept in memory, and shown on the Settings card.
- **Config fix:** `switchTo` and the startup fallback used `SaveConfig(Config{...})`, which would have wiped
  `backupDir`; they now use `db.UpdateConfig` (change one field, keep the rest).
- **Not included (not asked):** a manual "Back up now", a restore UI (restore = Open existing database…),
  a backup before **Wipe database** — worth considering, since Wipe is the one irreversible action.

### 2026-11-26 — Add Order "Final Rate" with optional markup
- **Decision:** Add Order shows a read-only **Final Rate** per line = the item's latest purchase-bill final rate
  (same "latest" rule and `calcLine` as the Stock Report) × (1 + markup/100), INR, 2 dp. Markup is optional at two
  levels — `companies.markup_percent` and `items.markup_percent` (migrations 15/16, nullable). **Item overrides
  company; neither set → no markup.** NULL means "not set" and 0 is a real value, so an item at 0% cancels a
  company markup. No purchase bill → `—`.
- **Why:** a reference to help the user pick the selling Rate. Computed on read from the bills and masters, never
  stored (house rule); display-only so it isn't on the saved order, order view or exports.
- **How:** `lib/markup.ts` (`effectiveMarkup`, `applyMarkup`, `finalRateByItem`); the "latest line per item" logic was
  extracted from `computeStockRows` into `latestLineByItem` in `lib/stockReport.ts` and is shared. `Item` carries a
  read-only `companyMarkupPercent` (JOIN) so the frontend resolves the effective markup from an item alone. Go
  `AddCompany/UpdateCompany/AddItem/UpdateItem` take a `*float64` markup (JS `null` = not set).
- **Alternatives:** store the marked-up rate on the order line (rejected: derivable, would go stale); default 0
  instead of NULL (rejected: can't tell "inherit" from "explicit 0%").

### 2026-11-26 — Add Purchase Bill: Last Final Rate + history
- **Decision:** each bill line shows the item's **Last Final Rate** (newest earlier purchase) with an "i" button opening
  a history dialog (Date / Bill No. / Final Rate / Change ▲▼ %), so price trends are visible when re-buying an item.
- **Rules:** "earlier" = every other saved bill for the item, regardless of date (newest by bill date, then bill id —
  the same rule as the Stock Report's latest line); in edit mode the bill being edited is excluded; each line of an item
  in a bill is its own row; final rate via the shared `calcLine`, using the item's *current* GST %/pack size like every
  other derived figure. Rising = red, falling = green (a higher purchase price is the bad direction).
- **Why:** derivable from existing bills → computed on read in `lib/purchaseHistory.ts` (`finalRateHistoryByItem`), no
  schema/Go change (house rule). Display-only; not in the saved-bill view or exports (not asked).
- **Process note:** the dev database is test data — leave test rows in it after testing (CLAUDE.md working rule).

### 2026-11-26 — Order Report renamed Sales Report; Company column added
- **Decision:** the Reports page's **Order Report** is now **Sales Report** (list row, on-screen view title, Excel sheet
  name, download filename `Sales Report (…).xlsx`, save-dialog title) and gains a **Company** column between City and Item
  (on screen and in the Excel). **Scope: this report only** — Print Delivered Orders / Export Delivered Orders (Excel) are
  customer-facing per-order documents with a fixed layout and keep their names and columns.
- **How:** user-visible text only; Go/TS identifiers (`OrderReportRow`, `WriteOrderReport`, `ExportOrderReport`,
  `orderReportColumns`) keep "order" since each row is a sales-order line, avoiding binding churn. Company is resolved
  on the frontend from the already-loaded item master (`itemId → companyName`) — order lines don't carry it — and passed
  as `OrderReportRow.CompanyName`; the Excel gets the column via the `colORCompany` iota constant (Item column width moved
  from D to D:E). Not a pure frontend change: the Excel is written in Go. No schema change.
- **Filter labels unchanged:** "All orders / Delivered only / Pending only" and "N lines across M orders" describe order
  status and counts, not the report's name.

### 2026-11-27 — Sales Report column order
- **Decision:** Sales Report (screen + Excel) columns are now: Delivery #, Date, Customer, City, Qty, Item, Pack Size,
  Rate, Final Amount, Company, GST %, HSN, Delivered?. Totals still sum Qty and Final Amount (label under Item).
- **Why:** user-requested layout (matches how they read/reconcile deliveries). Display-only; no data/schema change.

### 2026-11-29 — gopal-bot lives in this repo under `bot/` (separate Go module)
- **Decision:** The Telegram assistant ("gopal-bot") that turns the client's requests into GitHub issues → Claude
  Code PRs → releases lives in this repo at `bot/` as its **own Go module**
  (`github.com/thegamer1907/gopal-v2/bot`). Design, plan and bot-specific decisions: `bot/docs/DESIGN.md` and
  `bot/docs/PLAN.md`. Bot choices: Go; one active request plus a FIFO queue; Claude Opus 5.5 for every LLM call;
  dockerized from day one, host chosen later.
- **Why:** the bot's GitHub contract (labels, comment markers, `claude.yml`) can change in the same PR as the bot code
  that relies on it. A separate module keeps the bot's dependencies out of the Wails app's `go.mod`, and
  `wails build` / root `go build ./...` ignore it.
- **Guardrails:** the bot never auto-ships a PR that touches `bot/` or `.github/` (Claude must not be able to edit the
  bot's own rules). Bot releases use `bot-v*` tags, which don't match `build-windows.yml`'s `v*` trigger.
- **Trade-off accepted:** the bot's code and design docs are public (this repo is public). There are no secrets in the
  code; they all come from env.
- **Alternatives:** a separate private `gopal-bot` repo (the original brief). Rejected for the contract-drift reason above.

### 2026-11-29 — gopal-bot uses Claude Sonnet 5.5 with a 1-hour prompt cache
- **Decision:** the bot's agent runs on `claude-sonnet-5-5` (was Opus 5.5) and caches its fixed prompt block
  (instructions + FEATURES.md + UI.md, about 20k tokens) for 1 hour instead of 5 minutes.
- **Why:** API usage is billed separately from the Claude subscription. The client's messages are spread out, so a
  5-minute cache would mostly miss. Sonnet is half Opus's price.
- **Revisit if:** Hindi or answer quality is poor. `ANTHROPIC_MODEL=claude-opus-5-5` switches back with no code change.
  Details: `bot/docs/DESIGN.md` D3.

### 2026-11-30 — Claude Code builds confirmed requests via `.github/workflows/claude.yml`
- **Decision:** add `claude.yml` (anthropics/claude-code-action@v1). When gopal-bot labels an issue
  `ready-for-claude`, or someone comments `@claude`, Claude Code implements the spec on a branch and opens a PR.
  - **Login:** it runs on the Claude **subscription** (`CLAUDE_CODE_OAUTH_TOKEN`), not a per-token API key.
  - **GitHub token:** it acts with the **gopal-bot GitHub App's** token, so its PRs trigger other workflows and
    the bot is allowed to start it.
  - **CI rules:** in CI, Claude may commit to its branch and must open a PR, but must never push to `main`, tag
    or merge. It must never touch `bot/` or `.github/`, uses additive migrations only, and asks on the issue
    instead of guessing.
- **Photos:** bill photos are **never uploaded** to issues (this repo is public, and they show customer names,
  GST numbers and amounts). The bot describes what matters in words instead.
- **Why:** gopal-v2 had no automation for issues. A GitHub App gives the bot its own identity, and M6 needs its
  webhooks. The subscription keeps build cost flat.
- **Not yet:** `ci.yml` and the demo-screenshot pipeline (bot M6). Details: `bot/docs/DESIGN.md` §8.

### 2026-11-30 — Every code change comes with regression tests
- **Decision:** every code change (by Claude interactively or in `claude.yml`) adds tests that pin the new or fixed
  behaviour; a bug fix gets a test that fails without the fix. Go logic is tested in `internal/` (`_test.go`, and
  migrations are tested against an existing DB keeping its rows). Frontend logic lives in pure `frontend/src/lib`
  functions with Vitest `*.test.ts`; logic is moved out of components to make it testable. Existing tests are never
  weakened to make a change pass. Rule text: root `CLAUDE.md` (working rules) and rule 3 of `claude.yml`'s instructions.
- **Why:** requests will now be built unattended by Claude Code from the client's specs. Tests are what stop the
  next request from silently breaking the last one.
- **Not chosen (for now):** a component-test framework (e.g. React Testing Library); adding one needs its own entry here.

### 2026-11-30 — View/Edit Bills list: Bill number first
- **Decision:** list columns are now **Bill number · Date · Company · Qty · Amount** (client request #1). Only the list changed; detail view and other screens untouched. Sorting, search, date filter and default sort (Date, newest first) unchanged. Column order and filter logic live in `lib/savedBills.ts` (tested).

### 2026-11-30 — A generated fake dataset for tests and the CI demo (`internal/seed`, `internal/dbtest`, `cmd/seed`)
- **Decision:** `internal/seed.Populate(conn, today)` writes a small fixed fake business through the app's own
  `internal/db` functions, dated relative to `today`. It refuses a database that already has companies.
  - `internal/dbtest` gives tests a temp database, empty or seeded as of a fixed `dbtest.Today`.
  - `cmd/seed` writes the same data to a file, for M6's CI demo screenshots and local demos.
  - Delivered orders are re-dated with `UpdateDeliveredSalesOrder` after `MarkSalesOrderDelivered` stamps today
    (DECISIONS 2026-10-12), the same way a user would correct them.
- **Why:** tests had to hand-build rows, which led to thin regression tests. CI needs realistic data to screenshot.
  M6's upgrade check needs old-version databases to migrate.
- **Rules:**
  - never commit the dev or client database, or a hand-made `.db` (public repo; binary; goes stale)
  - seed data stays obviously fake (`00TEST…` GSTINs, `900000000x` phones), and a test enforces it
  - sale rates are per piece, above cost, also enforced by a test
- **CI demo plan (M6):** run the app with a temporary config/home folder whose default database is the seeded file.
  No change to how the app chooses its database, and no code path that could touch real data. Checked on macOS
  with a fake `HOME`. On Linux the variable is `XDG_CONFIG_HOME`. The demo script must wait for the backend
  before loading the page: a page loaded while the backend was still starting stayed on "Loading…".
- **Also:** PR #2's column-order test was hollow, because nothing in the app read `billListColumns`. The page now
  renders its headers and cells from that list, which was checked by temporarily reordering it, which fails the
  test. Four date-filter edge cases were added. `CLAUDE.md`'s test rule now says a test must exercise code the app
  runs, and that tests use `internal/dbtest`.
- **Client summary language:** `claude.yml` now asks Claude to write the PR's *For the client* section in Roman
  Hindi with a Devanagari copy, so gopal-bot can send it as is, without an API call to rewrite it.

### 2026-11-30 — CI on every PR (`ci.yml`): checks, bot tests, upgrade check, demo screenshots
- **Decision:** `.github/workflows/ci.yml` runs on every PR and push to main. Its jobs: `checks` (Vitest, frontend
  build, Go vet/test incl. the upgrade check), `bot` (gopal-bot's module), and `e2e-demo` (the real app in
  `wails dev` on Ubuntu 24.04 under xvfb with `-tags webkit2_41`, on a seeded fake database found via
  `XDG_CONFIG_HOME`; Playwright screenshots every screen into the `demo` artifact).
- **Upgrade check:** text SQL snapshots per release in `internal/db/testdata/upgrade/` (from
  `go run ./cmd/seed -snapshot vX.Y.Z`). They're migrated by `TestUpgradeFromReleaseSnapshots`, which fails on any
  lost row. Proven by a deliberately destructive migration that failed it. The first snapshot is v0.15.1: the schema
  is unchanged since that tag. It's a normal Go test rather than its own job, so it runs locally too.
- **Why:** PRs from Claude Code need automatic proof before anyone looks, the client's data must survive every
  update, and gopal-bot needs screenshots to show the client (M6). Free on a public repo.
- **Notes:**
  - the e2e package is separate (`e2e/package.json`), so the app's dependencies don't change
  - Wails' dev-mode bridge throws harmless errors in a plain browser; `demo.mjs` ignores errors from `/wails/ipc.js`
  - the app takes about 1 minute to start in CI

### 2026-11-30 — The demo shows only the PR's screens, before and after
- **Decision:** CI's demo no longer screenshots every screen.
  - **Picking the screens:** `e2e/plan.mjs` uses Claude's `<!-- demo -->` block in the PR body (`claude.yml` rule 9:
    routes plus `click:`, `field:`, `type:` and `key:` steps, using seed-data names). It cross-checks that against
    the changed files: a page maps to its routes through `App.tsx`, and a shared file to the pages that import it.
    Screens Claude missed are added with a note. If nothing is specific, every screen is shown, also with a note.
    At most 8.
  - **Shooting:** CI runs `main` ("before") and then the PR ("after"), each on its own freshly seeded database.
    `manifest.json` pairs the shots and records the source and notes. A failed step becomes a note, not a CI failure;
    the app crashing on the PR still fails CI.
- **Who supplies it:** Claude (it made the change), checked by the file mapping. Harshit sees the screen list and
  its source alongside the pictures, as the safety net (bot side, M6 step 3).
- **Found while testing:**
  - Stopping the app killed the CI step: the app had no process group of its own. `setsid` now starts it directly.
  - "The first text box" on list screens is the add form, and its Company picker also says "Search…", so a typed
    search went into the wrong box. Hence the explicit `field:"placeholder"` step.

### 2026-11-30 — When CI and Claude Code run (triggers and concurrency)
- **CI:** it runs on PRs, pushes to `main`, and by hand (`workflow_dispatch`), not on every push to a feature branch.
  Claude's branches always get a PR, and a draft PR runs CI for Harshit's own. `main` keeps its own run, because two
  PRs that each passed can still break each other. The demo job runs only on PRs that change the app (anything
  outside `bot/`, `docs/`, `*.md`, decided by a small `changes` job) and by hand. It never runs on `main`, where
  there's no before/after to show, so a bot-only or docs-only PR never sends the client a "new version" of nothing.
- **`claude.yml`, after issue #1 started 4 runs:** GitHub starts the workflow for every label and comment and can't
  filter by label name, so skipped runs are normal.
  - **Real bug:** the one-run-per-issue concurrency group sat at workflow level, which applies before the job's
    `if`. Runs for other labels arriving in the same second could cancel the `ready-for-claude` run, which
    survived on #1 only by ordering. The group now sits on the job, so only real runs compete.
  - **Loop guard:** Claude comments under the App's identity, which is in `allowed_bots`. A comment by the bot now
    triggers only if it starts with `@claude` (gopal-bot's change requests); people's comments trigger with
    `@claude` anywhere.

### 2026-11-30 — Add Order: red row border when Rate is below Final Rate (issue #4)
- **Decision:** a line gets a red outline round the whole row when its Rate is lower than its Final Rate (latest purchase final rate + markup). No border for empty Rate, no Final Rate (never purchased), or Rate equal/above. Warning only; save is not blocked; exports/reports unchanged. Logic: isBelowFinalRate / lineFinalRate in lib/markup.ts.
- **Why:** the client wants to notice selling below cost. Compared at the 2 decimals shown, so a Rate that looks equal to Final Rate never turns red.

### 2026-11-30 — gopal-bot merges, tags and releases on the client's 🚀
- **Decision:** when the client approves a demo (🚀), gopal-bot squash-merges the PR, tags the next patch version
  (`vX.Y.Z` + 1), which runs build-windows.yml, and sends him the release once it's published.
  - **Merge guards:** it merges only the exact commit he saw (merge with `sha`), only with CI green on it, and
    never a PR touching `bot/` or `.github/` without Harshit's `/approve <n>`.
  - **Hand merges:** a PR Harshit merges by hand is also tagged and released.
- **Why:** the whole point is that the client gets small changes without waiting on Harshit; the guards keep the
  "what he saw is what ships" promise and keep Claude out of the bot's own rules.
- **Release numbering:** patch bumps only. Harshit tags minor/major releases himself; the bot always continues from
  the highest `vX.Y.Z`.

### 2026-11-30 — Demos come from a per-PR demo script; issues get both labels at creation
- **Problem (issue #4 → PR #5):** the demo showed an empty Add Order form. The change (a red border when Rate < Final
  Rate) only appears after picking a customer and an item and typing a rate. Claude's one-line block had no steps,
  and the step language couldn't pick options or target the unlabelled Rate box. The changed-files check also added
  three unrelated screens that import the changed `lib/markup.ts`. The HTML-comment block was also invisible on GitHub.
- **Decision:**
  - **The script:** every PR that changes the app ships `e2e/demos/issue-<N>.mjs` (Playwright `show(page,
    expect)` per screen, `e2e/demos/README.md`, `claude.yml` rule 9). It reaches the change on the seed data and
    `expect`s it, adding `data-testid`s as needed.
  - **How CI uses it:** CI screenshots only after `show` passes on the PR. On `main` it stops at the `expect`,
    which gives the "pehle" picture.
  - **When it fails:** a failing or missing script fails CI, which triggers the existing auto-fix comment to
    Claude, so a useless demo can't reach the client.
  - **Regression:** all scripts stay and run on every PR as UI regression tests (`e2e/demos/example.mjs` is the
    first).
  - **Visible note:** the PR body gets a visible "## Demo" line.
- **Duplicate Claude runs (issues #1 and #4, 4 runs each):** GitHub logged `ready-for-claude` twice when it was added
  a second after the issue was created, so Claude was started twice. The bot now creates the issue with both
  labels in one call. `claude.yml` also gives label runs their own per-issue group where the newest wins, while
  comment runs still queue and are never cancelled.

### 2026-12-01 — Claude Code: a PR is always opened, checks run with `npm --prefix`, Opus model
- **Problem (issue #6):** Claude pushed `claude/issue-6-…` and posted a "Create PR" link without opening a PR. The
  action's built-in prompt says to post a link, and our rule 2 says `gh pr create`, so Claude follows one or the
  other from run to run. In the same run, 5 commands were blocked and Claude never ran `npm test` or the build. Our
  rule 4 said `cd frontend && npm test`, which the `Bash(npm test:*)` allowlist doesn't match.
- **Decision (`claude.yml`):**
  - **Rule 2:** now names the action's link instruction and tells Claude to ignore it.
  - **Rule 4:** lists the four checks as single commands from the repo root
    (`npm --prefix frontend test`, `npm --prefix frontend run build`, `go vet …`, `go test …`), and those forms are
    on the allowlist.
  - **Fallback step:** if a label run pushed a branch with commits but no PR, the workflow opens the PR
    (`Closes #N`) and comments `@claude` asking Claude to run the checks and write the full body. That comment
    starts one comment run, which never reaches this step, so it can't loop.
  - **Blocked-command log:** a step prints the commands the allowlist blocked, read from the run's execution file.
    `show_full_output` stays off because the repo is public and it prints every tool result.
  - **Model:** `--model opus`.
- **Issue #6:** its branch was deleted, and the label was removed and re-added so Claude rebuilt it from scratch.

### 2026-12-01 — Update prompt on launch (issue #6)
- **What:** `components/UpdatePrompt.tsx`, mounted once in `App.tsx`, runs `CheckForUpdate` once per launch. If a
  newer release exists it opens a controlled `AlertDialog` with the version, release notes, **Download & Install**
  and **Remind me later**.
- **Shared logic (`lib/updatePrompt.ts`):** `makeLaunchCheck` runs the check at most once (StrictMode mounts effects
  twice in dev) and turns up to date, offline and errors into `null`, so nothing is shown. `runInstall` is the
  Download & Install flow (status line, error handling), now used by both Settings → Updates and the prompt, so
  they can't drift apart.
- **Remind me later** only closes the dialog. Nothing is stored (no snooze, no skip-this-version), so the prompt
  comes back on the next launch, as the client asked. The dialog can't be closed while an install is running.
- **No Go changes.** `dev` builds never report an update (`updater.isNewer`), so the prompt never appears in
  `wails dev` or in other CI demos.
- **Demo:** `e2e/demos/issue-6.mjs` fakes a newer release by pinning `window.go.main.App.CheckForUpdate` in an init
  script, then reloads. Because every demo shares one page, `e2e/demo.mjs` now runs an optional per-screen
  `cleanup(page)` after the screenshot. Here it removes the fake and reloads, so the dialog can't block later
  regression scripts.

### 2026-12-01 — Claude Code: check the PR title and body on label runs
- **Problem (PR #7):** Claude opened the PR itself, but the body had no for-client or for-harshit sections (gopal-bot
  reads them by their markers, so the client would get no explanation) and no "## Demo" section, and the title was
  Claude's own. It was merged as is, because the code and the demo were fine.
- **Decision (`claude.yml`):**
  - **Rules:** rule 8 now says both sections are required and why. A new rule 10 tells Claude to check the PR with
    `gh pr view` and fix it with `gh pr edit`.
  - **Step:** the fallback step is now "Open or complete the PR". On a label run, it also checks an existing PR's
    title, `Closes #N`, the four markers and "## Demo". If anything is missing, one `@claude` comment lists it.
    Comment runs never reach the step, so it can't loop.
  - **Allowlist:** adds `node --check` and `npm --prefix e2e test`, two of the commands blocked on issue #6.
  - **Quote fix:** the `--append-system-prompt` string never had its closing quote. The action's parser read to
    the end of the block anyway. It's closed now.

### 2026-12-10 — Sales Report: Delivery # range filter (issue #8)
- **What:** Reports → Sales Report gets a Delivery # From / To pair (blank = open-ended), reusing
  `DeliveryNoCombobox` and the Delivered Orders cards' validation (now shared as `deliveryNoRangeErrors` in
  `lib/deliveredOrders.ts`). Filtering, labels and the filename moved from `Reports.tsx` into `lib/salesReport.ts`
  (`filterSalesReportOrders`, `salesReportFilename`), which both View and Download Excel use.
- **AND, not a mode toggle:** the spec asks for the selector style of Print Delivered Orders, but also that the date
  range and delivery status keep working together with it. So there is no By date / By delivery no. switch here; the
  From / To boxes sit under the status and date filters and all three always apply.
- **Pending orders:** they have no Delivery #, so once either end is set they never match (even with only "To").
  With both ends blank the filter is off and pending orders show as before.
- **Invalid range:** an unknown number or From after To shows the same field errors as the Delivered Orders
  selector, the preview says "Fix the delivery numbers above." and View / Download Excel are disabled.
- **No Go or schema change:** the Excel writer just lays out the rows it is given.

### 2026-12-10 — Sales Report without Totals; per-customer Reminder days (issue #10)
- **Sales Report Totals removed (client's request):** the Excel (`WriteOrderReport`) no longer writes the bold Totals
  row, and `orderReportColumns` defines no `total`, so the View has none either (`ReportTable` shows a Totals row
  only when `hasTotalsRow(columns)`). The auto-filter now covers header + data rows only. Purchase Summary and Stock
  Report keep their Totals rows (pinned by `reportColumns.test.ts`). The "N lines across M orders · total" summary
  line on the Sales Report card is not a Totals row and stays.
- **Reminder days storage:** nullable `customers.reminder_days INTEGER` (migration 17, additive). NULL = not set,
  so existing customers keep today's behaviour with no backfill. Values below 1 are refused in Go and in the form.
- **Due rule:** with N set, the customer is listed once `daysAgo >= N` (`isReminderDue`). The spec says "exceed N"
  but its example (last order 1 Dec, N = 7, shows from 8 Dec) is 7 days, so we follow the example.
- **Which date:** "days since last delivered order" is measured from the customer's latest order (the date the
  card already uses), not only delivered orders: there is no separate delivery date, and a customer with a newer
  pending order has clearly ordered lately.
- **Top-10 cap:** due customers with their own Reminder days are always listed; the cap of 10 applies only to
  customers on the standard rule. Otherwise a short custom reminder (e.g. 7 days) would be pushed off the card by
  customers lapsed for months, defeating the setting. Don't remind me is applied before everything, as before.
- **Bindings:** `frontend/wailsjs/go/models.ts` was updated by hand (`reminderDays?: number`), matching what
  `wails generate module` emits for a `*int64` field, because the CI job has no Wails CLI.

### 2026-12-10 — Release upgrade snapshots are added by CI, not by hand
- **Why:** v0.15.5 (issue #10) added migration 17, but no `internal/db/testdata/upgrade/v0.15.5.sql` was committed.
  The "add the snapshot before tagging" step was manual, and gopal-bot tags releases itself, so nobody ran it.
- **What a missing snapshot costs:** nothing breaks today, and the client's database isn't affected. The upgrade
  check (`TestUpgradeFromReleaseSnapshots`, in every CI run) just never tests later migrations against a database as
  v0.15.5 left it, with customers that have `reminder_days` set. A future migration that rebuilds `customers` or
  trips on that column would pass CI and only fail on the client's machine at launch.
- **Decision:** `build-windows.yml` has an `upgrade-snapshot` job on every `v*` tag. If `internal/db/migrate.go`
  changed since the previous `v*` tag and the snapshot isn't on `main` yet, it runs `go run ./cmd/seed -snapshot
  <tag>` on the tagged code and commits it to `main` as github-actions (main isn't protected). Adding one by hand
  before tagging still works: the job then skips. v0.15.5's snapshot was backfilled from `main`, whose app code is
  still exactly v0.15.5. Only the `applied_at` timestamps differ between runs.

### 2026-12-11 — Customer Notes (issue #12; Harshit's answers to the plan)
- **Storage:** `customers.notes TEXT NOT NULL DEFAULT ''` (migration 18, additive), not the nullable column the
  spec mentioned: it matches every other optional text column on `customers`, maps to a plain Go `string`, and
  '' = no notes. Existing customers read back with empty notes.
- **Input:** a multi-line textarea (Enter makes a new line), in the add form and in `EditCustomerDialog` (edit and
  quick-add modes). Added shadcn's `Textarea` as `components/ui/textarea.tsx` (without `field-sizing-content`,
  so `rows={3}` sets a fixed starting height).
- **Length cap: 500 characters.** The textarea's `maxLength` stops typing/pasting past it, so Add/Save validation
  is unchanged; Go (`checkCustomer`) also refuses more than 500, counted in characters (runes) so Hindi text gets the
  same allowance. Notes are trimmed on save, inner line breaks kept. A small "n/500" counter shows the cap.
- **Table:** a Notes column before Actions, one line truncated with "…", full text on hover (native `title`). Not
  sortable (sorting free text isn't useful).
- **Search:** the Customers search box also matches notes (`filterCustomers` in `lib/customers.ts`, which the page
  now uses for all its search matching).
- **Bindings:** `frontend/wailsjs/go/models.ts` updated by hand (`notes: string`), as `wails generate module`
  would for a `string` field; the CI job has no Wails CLI.

### 2026-12-11 — Customer Notes reverted, `customers.notes` dropped (issue #14; Harshit's answers to the plan)
- **Why:** Harshit asked for Notes (issue #12, v0.15.6) by mistake and wants it gone, column included.
- **Schema: migration 19, `ALTER TABLE customers DROP COLUMN notes;`** — the first deliberate column drop, a
  breaking change under the DATA_MODEL policy, explicitly approved by Harshit. **Existing notes are dropped, not
  archived** (Harshit: the feature was a mistake and the release was only hours old). Migration 18 stays in the list
  unchanged, since v0.15.6 installs recorded it; a fresh database runs 18 then 19. Nothing indexes or references the
  column, and the bundled SQLite supports `DROP COLUMN`. No customer row or other column changes.
- **Code:** a full revert of #12 — the Notes box (add form, `EditCustomerDialog`, so also Add Order's quick-add),
  the Notes column, notes search, `db.NotesMaxLen`/`checkCustomer`, `seed.AgarwalNotes`, and the shadcn
  `components/ui/textarea.tsx` (nothing else used it). `filterCustomers` stays in `lib/customers.ts` (the page uses
  it) without notes. `models.ts` edited by hand back to no `notes`, as `wails generate module` would.
- **Tests:** issue #12's tests were deleted (Harshit's call): `TestCustomerNotesRoundTrip`,
  `TestMigration18KeepsExistingCustomers`, `TestSeedCustomerNotes`, the notes cases in `customers.test.ts`, and
  `e2e/demos/issue-12.mjs`. Replaced by tests of the reverted behaviour (migration 19 on fresh and v0.15.6
  databases, search ignores notes) and `e2e/demos/issue-14.mjs`.
