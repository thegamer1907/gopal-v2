# Features

The backlog, grouped by status. When a feature moves to **Planned**, give it a short
spec (what it does, key behaviors). Move items between sections as work progresses:
**Idea → Planned → In Progress → Shipped** (or → Rejected, with a reason).

---

## Shipped

_Reverted (2026-12-11, issue #14; see Rejected): ~~**Customer Notes** (issue #12)~~ — optional free-text "Notes" on the Customers master: a multi-line box (max 500 characters, with an "n/500" counter) in the add form and the Edit customer dialog (also its quick-add mode on Add Order, prefilled when editing), and a Notes column in the Customers table (one line, cut off with "…", full text on hover; not sortable). The Customers search box also matches notes. New `customers.notes` column (migration 18, `TEXT NOT NULL DEFAULT ''`); existing customers get empty notes. Not shown on orders, reports, exports or the Dashboard. See DECISIONS._
_Done (2026-12-10, unreleased): **Sales Report: no Totals row** (issue #10, change 1) — the bold Totals row (Qty + Final Amount sums) is gone from the Sales Report Excel download and from its on-screen View. Purchase Summary and Stock Report keep their Totals rows. See DECISIONS._
_Done (2026-12-10, unreleased): **Per-customer Reminder days** (issue #10, change 2) — optional "Reminder days" on the Customers master (add form, Edit customer dialog, table column; new nullable `customers.reminder_days`, migration 17). The Dashboard's "Customers who haven't ordered lately" card lists a customer with Reminder days N only once N days have passed since their last order (and then always, outside the top-10 cap); blank keeps the standard rule; Don't remind me still applies. See DECISIONS._
_Done (2026-12-10, unreleased): **Sales Report: Delivery # range** (issue #8) — Reports → Sales Report gets a Delivery # From / To pair (same type-or-pick boxes as the Delivered Orders cards; blank = open-ended). It is AND-ed with the date range and delivery status, applies to View and Download Excel, and an unknown number (or From after To) shows an error and disables both buttons. Frontend-only. See DECISIONS._
_Shipped (2026-11-26, v0.15.0): **Sales Report** — the Order Report is renamed Sales Report and gets a Company column (before Item) on screen and in the Excel; the two Delivered Orders reports are unchanged. See DECISIONS._
_Changed (2026-11-27): Sales Report column order — Delivery #, Date, Customer, City, Qty, Item, Pack Size, Rate, Final Amount, Company, GST %, HSN, Delivered? (screen + Excel)._
_Shipped (2026-11-26, v0.15.0): **Add Purchase Bill: Last Final Rate + history** — a Last Final Rate column (the item's final rate last time it was bought) with an "i" button listing every earlier purchase (date, bill no., final rate, ▲▼ change). Frontend-only. See DECISIONS._
_Done (2026-12-01, unreleased): **Update prompt on launch** (issue #6) — each launch silently runs the same check as Settings → Updates; if a newer release exists, a dialog shows its version and notes with **Download & Install** (same flow and status line as Settings) and **Remind me later** (just closes; nothing stored, so it shows again next launch). Up to date, offline or an error shows nothing. No periodic re-checks or skip-this-version. Frontend-only. See DECISIONS._
_Done (2026-11-30, unreleased): **Add Order red border when Rate < Final Rate** — a line whose Rate is below its Final Rate (with markup) gets a red border round the whole row, live as Rate changes, on Add Order and edit order. Warning only; save is not blocked. See DECISIONS._
_Shipped (2026-11-26, v0.15.0): **Add Order Final Rate + markup** — read-only Final Rate column (latest purchase-bill final rate plus markup %); markup optional per company and per item (item overrides company), editable in the company/item add + edit forms. See DECISIONS._
_Shipped (2026-10-30, v0.14.0): **Automatic daily database backups** — first boot of each day saves a copy named for the previous day into a `DB backup` folder beside the DB (30 kept); folder changeable in Settings → Backups. See DECISIONS._
_Shipped (2026-10-30, v0.14.0): **Reports → View** — Purchase Summary, Stock Report, Order Report and Print Delivered Orders can be viewed on screen (same columns/Totals as the Excel; PDF shown inline) with a Back button, in addition to downloading. See DECISIONS._
_Shipped (2026-10-29, v0.14.0): **Two stock figures on the Items master and Add Order** — **Stock** (delivered orders only) and **Stock incl. Undelivered** (all orders), matching the Stock Report. See DECISIONS._
_Shipped (2026-10-29, v0.14.0): **Dashboard "Don't remind me"** — a Reminder column on the lapsed-customers card; the button opens a dialog (default 15 days; days/weeks/months) and hides that customer until the time is up, stored in the new `customer_snoozes` table. See DECISIONS._
_Shipped (2026-10-29, v0.14.0): **Item Tax Name** — optional info-only per-item field (Items add form/table, New/Edit item dialogs); not used in any export (it started as an export nickname the same day and was repurposed). Also the Less/Add line now reads `Less: 5 × Item` (no dash). See DECISIONS._
_Shipped (2026-10-29, v0.14.0): **Stock Report: delivered-only Quantity** + new last column **Quantity incl. Undelivered**; negative stock now shown (no money values). See DECISIONS._
_Shipped (2026-10-14, v0.12.0–v0.13.0): self-update relaunch fix, Rate History dialog scrolling, Dashboard row-click fix (WebKit)._
_Shipped (2026-10-14, v0.13.0): **Reports page as an expanding list** — one line per report, click to expand its options inline (one open at a time), replacing the card grid per client feedback. See UI.md / DECISIONS.md._
_Shipped (2026-10-13): **Stock Report: more columns.** "Stock" is renamed **Quantity**, and
five columns are added — GST %, Final Rate, Billing Rate, P&L, GST Value — giving Company ·
Item · Pack Size · HSN · GST % · Quantity · Final Rate · Billing Rate · P&L · GST Value.
Rates come from each item's latest purchase bill on/before the as-of date. A bold Totals
row sums Quantity, P&L and GST Value. See DECISIONS._

_Shipped (2026-10-13): **Delivered-orders selection by delivery number**, a new
**Export Delivered Orders (Excel zip)** report, and PDF tweaks. Print Delivered Orders and
the new Excel-zip card both choose orders By date or By delivery no. (From/To
type-or-pick comboboxes, blank = open-ended, unknown number = red error). The zip holds
one order-view-identical `.xlsx` per delivered order with the usual filename. PDF titles
are now `#N` and the Item column is fitted to the longest item name. See DECISIONS._

_Shipped (2026-10-13): **Print Delivered Orders** — a new `/reports` card that prints
every delivered order in a chosen date range as one A4 PDF, sorted by delivery number.
Reuses the existing per-order export's table format (Qty/Item/Unit/Rate/Amount, gross
Total, Less/Add deductions, net Total) but uncolored, horizontally centered, each table
headed "Order #N" (the delivery number), with multiple tables packed per page and a table
never split across a page break. PDF only, no Excel option. See DECISIONS._

_Shipped (2026-10-12/13): order export filenames now default to `{delivery no. or order
id, 3-digit padded} {nickname} {date}.{ext}` instead of `Order-{id}`; and marking an order
delivered now also overwrites its `date` to the actual delivery day, with Date joining
Qty/Rate as editable afterwards (previously frozen). See DECISIONS for the Stock
Report/Order Report "as of a past date" consequence this was weighed against before
shipping._

_Shipped (2026-10-13): generalized Rate History — the Add Order info button's dialog is
now a reusable, City/Customer-filterable view of an item's full sales history across every
customer (City · Customer · Date · Rate, both filters defaulting to "All"), not just the
one customer currently selected. Two new entry points: a **Rate history** button on the
Items master list (opens at All/All) and an info button per line on the order detail view
(opens prefiltered to that order's city/customer, matching Add Order's own prefill). See
DECISIONS._

_Shipped (2026-10-12): single-instance behavior — launching the `.exe` while it's already
running brings the existing window to the front instead of opening a second instance, via
Wails' built-in `SingleInstanceLock` (see DECISIONS)._

_Shipped (2026-10-12): the three `/reports` Excel exports now center-align their
Date/Bill No./HSN/Pack Size/quantity/GST % columns (header, data, and totals rows) instead
of Excel's default left/right alignment — money and free-text columns unchanged. See
DECISIONS._

_Shipped (2026-10-12): a "Mark delivered" button was added to the order detail
(read-only) view, alongside the existing `/orders` list-row and edit-page buttons — all
three share the same `MarkDeliveredDialog` confirmation._

_Shipped (2026-10-12): Stock Report now excludes items with zero or negative stock as of
the chosen date, instead of listing every item._

_Shipped in **v0.9.0** (2026-10-07): two more Reports cards — **Stock Report** (every
item's stock as of a chosen date, default today; Company/Item/Pack Size/HSN/Stock
columns, no Totals row — later narrowed to positive-stock-only, see the 2026-10-12 entry
above) and **Order Report** (a line-item register of sales orders — one row per order
line — filterable by a date range and a tri-state delivery status All/Delivered
only/Pending only; Date/Customer/City/Item/Pack Size/GST %/HSN/Qty/Rate/Final
Amount/Delivered?/Delivery # columns — Pack Size and Qty are whole numbers, matching the
app's quantities-are-always-whole convention — Totals row sums Qty + Final Amount only).
Both reuse the existing `ListItems`/`ListPurchaseBills`/`ListSalesOrders` bindings and
compute all date/stock math in the frontend (dates are free text, never SQL-comparable —
see DECISIONS). New `internal/reports/stock_report.go` + `order_report.go` (excelize, same
bold/frozen/auto-filtered-header convention as Purchase Summary) and a new shared `Select`
primitive (`ui/select.tsx`) for the delivery filter. See DECISIONS for the three technical
calls (frontend-only date math, the new `Select` vs. the existing boolean `Switch`, and the
one-off inline date picker)._

_Shipped in **v0.8.0** (2026-10-06): order delivery reworked from a reversible toggle to
**irreversible, numbered, and edit-locked** (see the 2026-10-06 WORKLOG/DECISIONS entries
for the full rework), plus an app-wide **UI density pass** stripping redundant chrome
(card padding, decorative headers, page titles) to fit more rows on screen._

_Shipped in **v0.7.0** (2026-09-28): order **delivered status** (reversible toggle,
list-row + edit-page buttons, "Show delivered" filter); **Copy Order Image** (WhatsApp
sharing via clipboard); **Download Excel/PDF for orders**; **custom pack size** per
order line (editable Pack Size, "Less"/"Add" export reformatting). See DECISIONS for the
notable technical calls in each._

_Patch after v0.6.0 (2026-09-27): five client-reported fixes — Add Order item-search
duplicate-row bug, Excel report number formatting (whole-number quantities, real GST %
percentage format), a wider two-line Add Order item dropdown, Customer state field not
saving free-typed text, and the top-nav wrap-spacing glitch on narrow windows. See
DECISIONS for detail on each._

_Shipped in **v0.6.0** (2026-09-27): the **Sales / Order Book** feature — Customers
master, Add Order (+ item stock, per-customer rate history), View/Edit Orders — plus the
`dd-mmm-yy` date format. v0.5.0 (2026-09-20): in-app self-update (Settings → Updates).
v0.4.0 (2026-09-20): **Reports** page + Purchase Summary Excel export.
v0.3.0 (2026-06-15): masters edit/delete, sortable + filterable tables with a
date-range filter, Indian (en-IN) number formatting, the reworded unsaved-changes dialog, and the
**top-nav redesign** (sidebar → flat top bar). v0.2.1 (2026-06-10): Company master,
items-belong-to-company, View/Edit Bills (edit/delete), Settings/DB management, batch-1 polish._

- **Download Excel / Download PDF for orders** — two more buttons beside "Copy Order
  Image" (order detail view) so an order can be saved as a file, not just copied to the
  clipboard. Same customer-facing content/style as the WhatsApp image (Qty/Item/Unit/
  Rate/Amount, yellow header/footer, black-bordered grid) rendered as real documents:
  `internal/reports/order_export.go`'s `WriteOrderExcel` (`excelize`) and `WriteOrderPDF`
  (new dependency `github.com/signintech/gopdf`, hand-drawn cells, bundled Nunito TTF
  font — the library has no built-in fonts). `App.ExportOrderExcel`/`ExportOrderPDF`
  mirror `ExportPurchaseSummary`'s native-Save-dialog pattern. Known cosmetic gap: the
  Excel export's totals use Western 3-digit grouping (Excel's `#,##0.00` format has no
  Indian-grouping option — same limitation the existing Purchase Summary export already
  has), while the PDF and image both show true Indian grouping (computed as plain text).
- **Custom pack size per order line** — a line's Pack Size field on Add/Edit Order is
  now editable (defaults to the item's master pack size, same as before) instead of
  read-only, for the rare case a specific carton is physically packed differently than
  standard (e.g. 18 instead of 20). Enter it as a **second line** for the odd carton(s)
  — the app already allows the same item on multiple lines. A small "Custom" badge marks
  any line whose pack size differs from master, in both Add/Edit Order and the read-only
  Order detail view. On-screen totals need no special handling — each line's own amount
  already uses its own (custom-if-set) pack size, so everything nets out automatically.
  **Exports only** (Copy Order Image / Download Excel / Download PDF) re-present this
  the way the client's reference image does: lines for the same item+rate are combined
  into one row shown at the standard pack size (gross), followed by the gross Total,
  then a `"Less: N unit — Item Name"` line per custom-pack-size line (or `"Add: ..."` if
  the custom size was larger than standard), and a final net Total. Stock tracking is
  unaffected (carton-level, confirmed with the client). Backend: `custom_pack_size`
  column on `sales_order_items` (migration id 9); export grouping/deduction logic lives
  once in `frontend/src/lib/salesOrder.ts` (`buildOrderExportGroups`), reused by the
  image, Excel, and PDF.
- **Copy Order Image (WhatsApp sharing)** — new "Copy Order Image" button on the order
  detail view (`/orders`, `OrderDetail`). Renders the order as a PNG in a purpose-built,
  customer-facing layout (`ShareableOrderImage.tsx`: yellow header/footer bars,
  black-bordered grid, header line `{customer nickname or name} - {city}` + date,
  columns Qty/Item/Unit(pack size)/Rate/Amount, bold total row — no GST%/HSN, and no
  packaging-type column since that's not tracked data; compact sizing — 11px font,
  tight `2px 6px` cell padding — so more line items fit in a smaller image) and copies it
  straight to the
  clipboard for pasting into a WhatsApp chat. The app never opens WhatsApp or builds a
  message itself — WhatsApp has no way to auto-attach a file via a link, so a manual
  paste is the whole interaction. Falls back to a native Save Image dialog only if the
  clipboard write itself fails (`navigator.clipboard.write()` is called synchronously
  with the click, handed a still-pending render promise, since Safari/WebKit revokes the
  click's clipboard permission across an earlier `await`). Backend:
  `App.SaveOrderShareImage` (`app.go`, fallback only) + `CustomerNickName`/`CustomerCity`
  added to `db.SalesOrder` (`internal/db/sales_orders.go`). Verified working on macOS
  (`wails dev`); clipboard-write behavior on the shipping Windows/WebView2 target is
  unverified — untested there, falls back to Save-dialog if it doesn't work.
- **Order delivered status — irreversible, numbered, edit-locked** (reworked 2026-10-06;
  originally shipped in v0.7.0 as a reversible toggle). Marking an order delivered is now
  **one-way** and **assigns a sequential delivery number** (first = 1, then last + 1 —
  deleting an order leaves a permanent gap rather than one that gets refilled). Markable
  from the same two places as before — an inline icon button per row in the `/orders` list
  (`SavedOrders.tsx`) and a "Mark delivered" button on the order's edit page
  (`AddOrder.tsx`) — but now behind a **confirmation dialog** (shared
  `MarkDeliveredDialog`), the way deleting already was. A delivered order is **frozen apart
  from Qty and Rate**: no adding/removing lines, no item swap, no pack-size change, no
  customer or date change — enforced in Go, not just disabled in the UI, so a stale frontend
  can't get around it. The `/orders` "Delivered only" toggle is now **exclusive** (on =
  delivered only, off = undelivered only); the delivered list carries a sortable
  **Delivery #** column and the detail/edit header shows a `Delivered #N` badge. The number
  is deliberately **in-app only** — the WhatsApp image and the Excel/PDF exports are
  unchanged. Deleting a delivered order is still allowed. Backend: `delivery_number` column
  (migration id 10, backfilled by id 11) as the source of truth, with the old `delivered`
  boolean kept in sync purely so an updater rollback to an older build still reads correctly;
  `MarkSalesOrderDelivered` + `UpdateDeliveredSalesOrder` in `internal/db/sales_orders.go` +
  `app.go`, and the codebase's first sales-order tests. See DECISIONS for the column-over-table
  call and the accepted number-reuse wrinkle.
- **Customers master** (first piece of the **Sales / Order Book** feature) — new
  `/customers` page: add/edit/delete customers (Name, Nick Name, Address 1/2, City, State,
  Pincode, GSTIN, Mobile). Only **Name and City are required**; everything else can be
  filled in later. **State** is a type-to-filter combobox (`StateCombobox`, mirrors
  `CompanyCombobox`) over the 28 Indian states + 8 union territories, not free text and
  not a plain dropdown. List table shows every field, with Address 1/2 merged into one
  Address column. **Delete is reference-guarded** — refuses with a friendly count once a
  sales order uses the customer. Backend: `internal/db/customers.go`
  (`AddCustomer`/`UpdateCustomer`/`DeleteCustomer`/`ListCustomers`, passed as a whole
  `db.Customer` struct).
- **Add Order** (second piece of Sales / Order Book) — new `/orders/new` page, closely
  mirroring Add Purchase Bill: a Customer header (`CustomerCombobox`, filters by
  name/nickname/city; quick-add reuses `EditCustomerDialog`'s new create mode) + Date,
  then line items with a **global** item search (`ItemCombobox`, now cross-company via a
  new `showCompany` display flag) — **disabled until a customer is chosen** — showing
  Pack Size/GST %/HSN/**Stock** read-only, user-entered Rate and Qty, and a calculated
  **Final Amount** (`Rate × Qty × Pack Size`, `lib/salesOrder.ts`). **Rate auto-prefills
  from the customer's own rate history for that item** (latest past order, blank if none),
  derived client-side from that item's full rate history — no separate history table,
  just a query over past `sales_order_items`/`sales_orders`/`customers` — plus an info
  button opening the generalized, City/Customer-filterable `RateHistoryDialog` (also
  reused on the Items master list and the order detail view — see below and DECISIONS.md).
  **Changing the customer after lines have items** prompts to recalculate rates for the
  new customer, keep them as-is, or cancel the switch (a client-side re-filter of the
  already-cached history, no new fetch). Totals row sums Qty and Final Amount. No order
  number (just the internal id). **Also serves as the order editor** (`/orders/:id/edit`,
  see View/Edit Orders below) — same dual-purpose component as `AddPurchaseBill.tsx`.
  Backend: `sales_orders`/`sales_order_items` tables, `internal/db/sales_orders.go`
  (`AddSalesOrder`, `ItemRateHistory`, plus the CRUD listed below).
- **Item stock** — a **Stock** column on both Add Order's line items and the Items
  master table: total purchased minus total sold, **derived** on every read (a query
  addition to the existing `itemSelect`, not a new table/column) so it's always current
  and never needs syncing. No over-sell validation — shown for reference only.
- **View/Edit Orders** (third piece of Sales / Order Book) — new `/orders` page, a
  near-verbatim structural copy of View/Edit Bills: list (Customer · Date · Qty · Final
  Amount, sortable, search by customer, date-range filter) → read-only detail (Edit →
  reopens `AddOrder.tsx` in edit mode; Delete → confirm → cascade) → back to the refreshed
  list. No Stock column on the detail view (Stock is for planning a *new* order, not a
  fact about a saved one). Because Stock and rate history are both derived live, editing
  or deleting an order needs no extra sync code — every other screen picks the change up
  automatically. Backend: `ListSalesOrders`/`GetSalesOrder`/`UpdateSalesOrder`/
  `DeleteSalesOrder` in `internal/db/sales_orders.go`, each mirroring the matching
  Purchase Bill function.
- **Date format `dd-mmm-yy`** (2-digit year) — replaced `dd-mmm-yyyy` everywhere a date is
  shown or typed. `parseDate` stays permanently tolerant of the legacy 4-digit form (real
  bills already existed in that format) and `displayDate` normalizes any stored string to
  the current form for display — no data migration.

- **In-app self-update** — new **Updates** section on Settings: shows the running version,
  a **Check for Updates** button (polls the GitHub Releases API), and — when a newer release
  exists — the release notes plus a **Download & Install** button that downloads the new
  `.exe`, verifies it against a published SHA-256 checksum, replaces the running binary
  (`github.com/minio/selfupdate`, one-generation rollback backup), relaunches, and quits.
  Version is embedded at build time via `-ldflags -X main.version=...` in
  `build-windows.yml`. The destructive replace step is hard-guarded to Windows (the only
  platform this app ships on); the check itself is safe to run anywhere, including
  `wails dev`, where it always reports "no update" by design. **v0.5.0 is the first
  release that carries this — the actual replace-and-relaunch mechanic hasn't been
  exercised on real Windows yet; that's the client's plan for this release.**
- **Reports — Purchase Summary** — new `/reports` page (own top-nav link), a card-grid of
  downloadable reports (extensible — more report types are just more cards). First report:
  **Purchase Summary**, a line-item register of every purchase-bill line across a chosen date
  range (or all, when no range is picked), exported as a real `.xlsx` workbook — typed date
  cells (`dd-mmm-yy`) and typed number cells (accounting-style: money 2-decimal + thousands
  separator, quantity/rate-support columns plain 2-decimal, HSN a plain integer), a frozen +
  auto-filtered header, and a bold Totals row. Report math is computed in the frontend (reuses
  `calcLine`, never re-derived) and handed to a new Go method (`ExportPurchaseSummary`, backed
  by `internal/reports` + `excelize`) that only lays it out and saves it via the native
  save-file dialog.

- **App navigation shell** — a **flat, always-visible top navigation bar** (`src/components/TopNav.tsx`):
  wordmark + all page links in one row (currently Dashboard · Add Purchase Bill ·
  View/Edit Bills · Add Order · View/Edit Orders · Items · Companies · Customers ·
  Reports — grows as pages are added) with Settings + Logout on the right; active route
  highlighted. Launches **maximised**; **Logout** quits (confirm). Routing via
  `react-router-dom` (`HashRouter`). (Replaced the original collapsible left sidebar per
  client feedback.)
- **Dashboard** — landing page: "Hare Krishna" greeting + a **"Customers who haven't ordered lately"** card (shipped 2026-10-14, v0.13.0): each customer's latest order, oldest first, top 10 — name, last-order date, days ago, order value; a row opens that order (`/orders/:id`). Other KPIs still TBD.
- **Company master** — `companies` (surrogate `id` PK + unique `name`). Companies page under
  *Masters*; picked/created inline on the bill via `CompanyCombobox` + `NewCompanyDialog`.
- **Item master (company-scoped)** — `items` has `id` PK + **`company_id` FK**, unique
  `(company_id, name, pack_size)`. Items page has a company picker + Company column.
- **Add Purchase Bill** — company-first data-entry screen: header (Company combobox, Bill
  number, Date in **dd-mmm-yy**) + searchable line items **fetched per company**, live calc
  columns (GST amt, totals, Final Rate), running totals, add-new-item/company dialogs,
  unsaved-changes guard, centered Save, transactional save.
- **View/Edit Bills** — `/purchase-bills`. List → read-only detail with **Edit** (reopens the
  bill form prefilled; saving = **complete overwrite** via `UpdatePurchaseBill`) and **Delete**
  (confirm → cascade). Backend: `ListPurchaseBills` / `GetPurchaseBill` / `UpdatePurchaseBill`
  / `DeletePurchaseBill`.
- **Settings — Database management** — `/settings`: shows the active DB path; **open existing**
  / **create new** (native dialogs) / **wipe**. Path persists in `config.json` (`db.ActivePath`)
  with fallback to default. Switching/wiping reloads the app.
- **Windows build/release CI** — `.github/workflows/build-windows.yml` builds on
  `windows-latest` and, on a `v*` tag push, publishes a **GitHub Release** with the `.exe`.
  Repo: `github.com/thegamer1907/gopal-v2`.
- **Masters edit/delete** — Items and Companies tables each have per-row **Edit** (dialog reusing
  the add fields; item edit can also move it to another company) and **Delete** (controlled confirm;
  **reference-guarded** in Go — refuses with a friendly count when items/bills/lines still use it).
  Backend: `UpdateItem`/`DeleteItem`, `UpdateCompany`/`DeleteCompany`.
- **Sortable + filterable tables; Indian number format** — all list tables (Items, Companies,
  View/Edit Bills) have clickable **sortable column headers** (`useTableSort` + `SortableHeader`)
  and a **search box**; dated tables get a **date-range filter** (`DateRangeFilter`). The
  **View/Edit Bills** list is reordered to **Bill number · Date · Company · Qty · Amount**
  (Qty = Σ taxQty+dQty), defaults to **newest date first**. Amounts render **Indian-style**
  (`1,20,300.00`) via `fmt`; quantities whole via `fmtQty`.

## In Progress
_None._

## Planned
- **Dashboard content** — more KPIs / lists beyond the lapsed-customers card.
- **As-billed snapshots** — optionally store GST%/name on the bill line so historical bills
  don't shift when the master changes.
- **Order number** — whether/how to add one to Sales orders is still open; not needed
  for v1.

## Ideas
_Capture raw feature ideas here as they come up (from us or the client)._

## Rejected
_When we reject an idea, note it here with a one-line reason._
- **Customer Notes** (issue #12, shipped in v0.15.6; reverted 2026-12-11, issue #14) — Harshit had asked for it
  by mistake. The Notes box, Notes column and notes search are gone, and migration 19 drops `customers.notes`
  (any notes typed on v0.15.6 are deleted). See DECISIONS 2026-12-11.
