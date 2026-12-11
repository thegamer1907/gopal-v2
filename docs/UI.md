# UI / UX

Screens, flows, and visual decisions, recorded as they firm up.

## Stack & conventions
- **shadcn/ui** (new-york style, **neutral** base color) on **Tailwind CSS v4**.
  Theme is **light only** (see `DECISIONS.md`).
- Components are copied into `src/components/ui/` and are **owned/editable** — not a
  runtime library. Add more with `npx shadcn@latest add <name>` (config in
  `frontend/components.json`).
- **Path alias:** `@/` → `frontend/src/` (set in `vite.config.ts` + `tsconfig.json`).
- **Theme tokens** live in `frontend/src/index.css` (`:root` variables + `@theme inline`
  mapping). Change look/feel there. A `.dark` block can be added later if we revisit the
  light-only decision.
- **Font:** Nunito (bundled at `src/assets/fonts/`, loaded via `@font-face` in `index.css`).
- **Utility:** `cn()` in `src/lib/utils.ts` merges class names (used by all components).
- **Numeric fields:** use `NumberInput` (`src/components/NumberInput.tsx`) instead of
  `<Input type="number">` — a plain text box (no up/down spinner) that accepts digits and a
  single decimal point only (`inputMode="decimal"`). It takes `value: string` /
  `onChange: (v) => void`.
- Icons: **lucide-react**.
- **Dates** display/enter as **dd-mmm-yy** (month in words, 2-digit year) via the shared **`@/lib/date`**
  (`formatDate` / `todayDate` / `parseDate`) — use it everywhere a date is shown or typed.
- **Numbers** render Indian-style (lakh/crore grouping) via **`@/lib/purchaseBill`**: **`fmt`**
  for monetary amounts (always 2 decimals, e.g. `1,20,300.00`) and **`fmtQty`** for quantities
  (whole numbers, e.g. `1,250`). Both `Intl.NumberFormat('en-IN', …)` + NaN-guarded. Use them
  everywhere a value is shown; never `toFixed`/`toLocaleString` ad hoc. Raw catalog numerics
  (Pack Size, GST %, HSN) stay unformatted.
- **List tables are sortable + filterable.** Reusable bits: **`useTableSort`** (`@/hooks`) takes
  the rows + a `{key: accessor}` map (accessor returns string/number/Date) and returns
  `{sorted, sortKey, sortDir, toggle}`; **`SortableHeader`** (`@/components`) renders a clickable
  `TableHead` with the direction chevron. Pair with a `useMemo` search filter (Search-icon
  `Input`) feeding the rows into `useTableSort`. Tables with a **date** column also get a
  **`DateRangeFilter`** (`@/components`, Popover + range `Calendar`) — feed its `{from,to}` into
  the same filter `useMemo`.
- **Input borders** are deliberately darker than card/table borders: the `--input` token
  (`index.css`) is a heavier gray than `--border` so entry boxes read clearly on bright screens.
- **Data-entry pages follow a required pattern** (see `DECISIONS.md`, 2026-06-09): disable the
  submit button until `isValid` (all required fields filled — `0` counts as filled), and wire
  the unsaved-changes guard (`setDirty(isDirty)` via effect + clear on unmount) so navigating
  away warns first. Applies to Add Purchase Bill, Items, Companies, and every future form.
- The **frontend-design** plugin/skill is installed — use it when building the real
  screens for a distinctive, polished look beyond the shadcn defaults.

---

## App shell & navigation
- **Window:** launches **maximised** (`WindowStartState: options.Maximised` in `main.go`) —
  fills the screen but keeps the OS title bar.
- **Layout** (`src/App.tsx`): a **flat, always-visible top navigation bar**
  (`src/components/TopNav.tsx`) above the routed content — an outer `div.flex.h-svh.flex-col`
  › `TopNav` + `<main className="flex-1 overflow-auto px-6 py-4">`. The `<main>` is the
  **full-width** padded content area that fills the window and scrolls **vertically**. No
  max-width cap, so wide screens (e.g. the bill line-items grid) use the whole window — and
  there's no sidebar eating width. Each page lives in `src/pages/`. (Replaced the old
  collapsible left sidebar — see `DECISIONS.md` 2026-06-15.)
- **Top bar** (`h-14`, `border-b`): left side is the **GopalOne wordmark** + the primary
  `NavLink`s in one row — Dashboard · Add Purchase Bill · View/Edit Bills · Add Order ·
  View/Edit Orders · Items · Companies · Customers · Reports;
  right side (`ml-auto`) is **Settings** (gear) and **Logout** (closes the app via `Quit()`
  after a "Close GopalOne?" confirm `AlertDialog`). Links are styled with
  `buttonVariants({variant:'ghost', size:'sm'})`; the **active route** gets a filled
  `bg-muted`/`font-medium` look via an exact-path `isActive` (so sibling routes like
  `/purchase-bills` and `/purchase-bills/new` don't both light up). Everything is always
  visible — nothing to collapse or open.
- **Routing:** `react-router-dom` + `HashRouter` (see `DECISIONS.md`). To add a page:
  create it in `src/pages/`, add a `<Route>` in `App.tsx`, add an entry to the `links` array
  in `TopNav.tsx`.
- **Unsaved-changes guard:** an `UnsavedChangesProvider` (`src/components/UnsavedChanges.tsx`)
  exposes `{dirty, setDirty}`. A page that holds unsaved edits calls `setDirty(true)` (clearing
  it on save/reset/unmount). `TopNav` intercepts nav-link clicks while `dirty` and shows an
  `alert-dialog` titled **"Save your changes before leaving?"** with a **top-right ✕** (closes =
  keep editing) and two buttons: **"Discard changes"** (outline; discards and navigates) and
  **"Continue editing"** (primary/default, auto-focused; just closes). Add Purchase Bill is the
  first consumer.

## Density — read before adding a screen
The client's standing feedback is that the UI **uses too much space**, so a density pass
(2026-10-06) stripped the redundant chrome app-wide. The rules that came out of it:

- **No page `<h1>` + subtitle** on a screen the top nav already names. The nav link is the
  page title. An `<h1>` is right only where the nav *doesn't* name the state — the edit-mode
  "Edit order" / "Edit purchase bill" headings, which are `text-base`, not `text-2xl`.
- **No `CardHeader` over a form or table that speaks for itself.** A card wrapping the
  Customer/Date fields doesn't need to say "Order details"; a card wrapping the line-items
  table doesn't need to say "Line items". Keep a `CardHeader` only where it carries real
  identity — a record ("Order #7", "Bill MDUN/26-27/1085"), a section (Settings' "Database",
  "Updates") or a tile (Reports' "Purchase Summary").
- **If a description states a non-obvious behaviour, keep the fact and drop the sentence** —
  move it inline as `text-xs text-muted-foreground` next to the Add/Save button, where it
  costs no height (e.g. "Rate prefills from this customer's last order for the item, if any."
  on Add Order; "Only Name and City are required." on Customers).
- **Record counts live in the toolbar**, to the right of the search box — never as a
  standalone line above the card.
- **Drop a field `<Label>` to `className="sr-only"` only when the placeholder already names
  the field**, and only if every field in that row loses its label too (a half-labelled row
  misaligns). Keep the label when the placeholder is an example *value* (Pack Size "100",
  GST % "18", HSN "3401"). Use `sr-only` rather than `aria-label` — `CompanyCombobox` and
  `ItemCombobox` don't forward arbitrary props.
- **List tables use `CardContent className="p-0"`** with `pl-4` on the first cell/header and
  `pr-4` on the last, so the table sits flush in the card and still lines up with the search
  box above.
- `Card` defaults are `py-4`/`gap-4`/`px-4`; page roots are `space-y-4`; `<main>` is `py-4`;
  empty states are `py-10`.
- **`CardHeader` is `display: grid`.** `flex-row` alone does nothing to it — use `flex` if
  you want its children on one row. (Three pages shipped with that bug for months.)
- **Control sizing is deliberately untouched** — input/button heights, table row height and
  font size are all unchanged, on the client's explicit call. Don't shrink them without
  asking; see DECISIONS.md.

## Screens
### Dashboard (`/`)
- Centered "Hare Krishna" greeting, then one `Card`, **"Customers who haven't ordered
  lately"** (2026-10-14): table Customer (`customerShareLabel` — nickname||name - city) ·
  Last order (`dd-mmm-yy`) · Days ago · Order value (`fmt`). Each customer's *latest* order
  (`@/lib/lapsedCustomers`, max parsed date, ties → higher id), **oldest first, top 10**, no
  day threshold; customers who never ordered are not listed. **Reminder days (2026-12-10,
  issue #10):** a customer with their own Reminder days N (Customers master) is listed only
  once N days have passed since their last order (last order 1-Dec, N = 7 → from 8-Dec), and
  when due is always listed (the top-10 cap applies only to blank-Reminder-days customers).
  Blank = the standard rule above. Snoozes still apply first. The whole row is clickable
  (`onClick` → `navigate`) and the name is a real `<Link>` to `/orders/:id` for keyboard use.
  **Don't use a `::after`-stretched link on a `<tr>`**: WebKit (the desktop webview) doesn't
  make `<tr>` a positioning container, so every row's overlay covered the whole table and only
  the last row worked (Chrome hides this). A last **Reminder** column holds a **Don't remind me**
  button (2026-10-29): it opens one page-level controlled dialog (kept outside the `<tr>` so portal
  clicks can't bubble into the row's navigate; the row handler also ignores clicks on `button`) —
  "Don't remind me for [number, default 15] [days|weeks|months]"; saved customers vanish from the
  list (see DECISIONS). Empty list after snoozing reads "No customers to remind right now."
  Value = ex-GST Final Amount
  (`finalAmountOf`, shared with View/Edit Orders). More KPIs TBD.

### Add Purchase Bill (`/purchase-bills/new`) — top-nav "Add Purchase Bill"
- **Header card** — Company name, Bill number, Date. **Company** is a `CompanyCombobox`
  (mirrors the item search): type to filter the cached company master; pick one, or **"Add
  '…' as new company"** opens `NewCompanyDialog` → `AddCompany` → pushed into the cache and
  selected. The selected value is the full company (id + name); the bill is saved with its
  `company_id`. Save stays disabled until a company is chosen. Date is a text field in
  **dd-mmm-yy** (month in words, 2-digit year, e.g. `09-Jun-26`; defaults to today) and is
  stored as entered. It has **both** a free-typed text box and a **calendar popover** (shadcn
  `calendar` + `popover`, react-day-picker) behind a calendar icon; both drive one `date`
  string — picking a day writes `dd-mmm-yy`, and the calendar opens on the currently-typed
  date when it parses (the calendar popup's own month/year heading is react-day-picker's own,
  independent of this format — full month name + 4-digit year, unchanged). Format/parse via
  the shared **`@/lib/date`** (`formatDate` / `todayDate` / `parseDate` / `displayDate`) —
  `parseDate` also still accepts the legacy 4-digit-year form so bills saved before the
  2026-09 switch keep working; `displayDate` normalizes any stored string to the current
  form for display, so old bills show `dd-mmm-yy` on screen too without any data migration.
- **Line items** — a wide, horizontally-scrollable grid. Each line:
  - **Item search** (`ItemCombobox`): items are **company-scoped** — fetched via
    `ListItemsByCompany(company.id)` whenever the header company changes, not a global
    cache (corrected 2026-09-26; this previously said "all items cached via `ListItems`",
    which was never accurate for this page). Typing filters and shows suggestions as
    "name · pack size". Selecting one fills the line and pulls its Pack Size / GST % (shown
    read-only, used in formulas). The suggestion list is **rendered in a portal**
    (fixed-positioned under the input) so the horizontally-scrolling grid doesn't clip it
    or gain a stray vertical scrollbar. A `showCompany` prop (off by default, so this
    page's look is unchanged) additionally shows the item's company in the dropdown row —
    added for Add Order, whose item search *is* global across every company.
  - **Column order** (left→right): Item · Pack Size · GST % · **Tax Qty · Tax Value · D Qty ·
    D Value** (inputs) · **GST Amount · Tax Bill Amount · Bill Value · Billing Rate · Final
    Rate** (calculated, shaded band) · **Discount · Remarks** (inputs) · delete.
  - Headers are **center-aligned and wrap** (`leading-tight`, no `whitespace-nowrap`);
    qty columns are narrow (`w-14`) since values are short. Inputs use `NumberInput`.
  - **Calculated (read-only, muted) columns**, recomputed live (display names → formula):
    GST Amount = TaxValue×GST%/100 · Tax Bill Amount = TaxValue+GST Amount ·
    Bill Value = Tax Bill Amount + D-Value ·
    Billing Rate = TaxValue/TaxQty · Final Rate = (BillValue/(TaxQty+D-Qty))/PackSize.
  - **Add row** / per-row delete. A **table footer "Totals" row** shows running sums for
    **every column except** Pack Size, GST %, Billing Rate, Final Rate and Remarks — i.e. Tax
    Qty, Tax Value, D Qty, D Value, GST Amount, Tax Bill Amount, Bill Value, and Discount.
- **Add new item on the fly** (`NewItemDialog`): if a search has no match, “Add … as new
  item” opens a dialog (Item / Pack Size / GST % / HSN) → `AddItem` → pushed into the cache
  and selected for the line.
- **Save** persists the whole bill via `AddPurchaseBill` (header + lines, one transaction);
  shows a confirmation and resets the form. The button is **disabled until the form is
  valid**: header (Company, Bill number, a real dd-mmm-yy date) filled, **at least one
  complete line**, and **no partially-filled line** left over. The **Save button is centered**
  at the bottom of the page. Mandatory line fields are the
  item + the four numeric inputs (Tax Qty, Tax Value, D Qty, D Value); **Discount and Remarks
  are optional**.
- Built with shadcn `Card`, `Input`, `Label`, `Button`, `Dialog` + lucide icons; the line
  grid is a plain scrollable `<table>` (many columns).
- **Doubles as the bill editor:** the same component also serves `/purchase-bills/:id/edit`
  (route param via `useParams`). In edit mode it prefills the header + lines from
  `GetPurchaseBill`, shows an "Edit purchase bill" heading + an **Update bill** button, and on
  save does a **complete overwrite** via `UpdatePurchaseBill` then returns to View/Edit Bills.
- **Last Final Rate** (2026-11-26, muted, read-only; right after Final Rate, with an **"i"** button in the same
  cell): the item's final rate the last time it was bought (newest earlier purchase), 2 dp; `—` and a disabled "i"
  when the item has never been bought or no item is chosen. The "i" opens `PurchaseRateHistoryDialog` — **Date ·
  Bill No. · Final Rate · Change**, newest first, where Change is ▲ red (price rose) / ▼ green (fell) with the amount
  and % against the purchase before it (oldest row `—`). Derived on read from all other saved bills (the bill being
  edited is excluded in edit mode); the bills reload after each save so a just-saved bill counts immediately. Display-only.


### View/Edit Bills (`/purchase-bills`) — top-nav "View/Edit Bills"
- **List → detail**, single page (`src/pages/SavedBills.tsx`). Loads all bills via
  `ListPurchaseBills` on mount (`refresh()` is reused after a delete).
- **List:** a card with a table of bills — columns **Bill number · Date · Company · Qty · Amount**,
  where **Qty** = Σ(taxQty + dQty) over the bill's lines (`fmtQty`) and **Amount** = total Bill
  Value (`fmt`). **Default sort: Date, newest first**; every column header is a `SortableHeader`.
  Above the table: a **search box** (filters by company **or** bill number) and a **`DateRangeFilter`**
  (keeps bills whose date falls in the chosen inclusive window; `to` is treated as end-of-day).
  Rows are clickable (hover highlight); empty state when none saved, and a "no match" state when
  filters exclude everything.
- **Detail:** clicking a row swaps in a read-only view — a **"Back to all bills"** button plus
  **Edit bill** and **Delete** actions, a header card (Bill number / Company · Date), and the
  **same line-items grid as Add Purchase Bill** but display-only, with the footer **Totals** row.
  - **Edit bill** → navigates to `/purchase-bills/:id/edit` (the same bill form in edit mode).
  - **Delete** → a controlled `AlertDialog` confirm → `DeletePurchaseBill` → back to the list
    (refreshed). Line items are removed by the DB cascade.
- **Calculated columns** (GST Amount, Tax Bill Amount, Bill Value, Billing Rate, Final Rate)
  are **not stored** — recomputed from the saved raw fields via the shared `calcLine` helper in
  **`src/lib/purchaseBill.ts`**. Item **name/pack/GST** come from the backend's JOIN on the
  line's `item_id` (current master value), so no separate lookup is needed.

### Add Order (`/orders/new`) — top-nav "Add Order" (first piece of the Order Book / Sales feature)
- `src/pages/AddOrder.tsx`. Closely mirrors Add Purchase Bill, adapted for a Customer
  header instead of a Company: an untitled header card (Customer, Date) + an untitled
  line-items card, Save centered below both, same unsaved-changes guard. No order number (just the
  internal id) — that field doesn't exist for orders.
- **Also serves as the order editor**, exactly like `AddPurchaseBill.tsx` doubles as the
  bill editor: the same component handles `/orders/:id/edit` (route param via
  `useParams`). Edit mode prefills header + lines from `GetSalesOrder`, shows an "Edit
  order" heading + "Update order" button, and saves via a **complete overwrite**
  (`UpdateSalesOrder`) before returning to View/Edit Orders — unless the order is delivered,
  in which case it saves through the narrow `UpdateDeliveredSalesOrder` instead (see the
  delivered-order section below). The customer is resolved from
  a freshly-fetched full customer list (not a partial reconstruction the way Add Purchase
  Bill does for Company) since `CustomerCombobox` dereferences fields — nickname, city —
  that a partial object wouldn't have. Each existing line's rate history is fetched (info
  button works immediately) but its **Rate is left exactly as saved**, not re-prefilled
  with today's latest.
- **Customer** (`CustomerCombobox`): types filter the cached customer list by **name,
  nickname, or city**; the dropdown/seeded-input label reads "Name (Nickname) · City" so
  similarly-named customers are easy to tell apart. **"Add … as new customer"** opens
  `EditCustomerDialog` in its create mode (see Customers, below) — only Name and City are
  required, the rest can be filled in later. **Date** is the same free-typed +
  calendar-popover `dd-mmm-yy` field as Add Purchase Bill.
- **Line items** — unlike Add Purchase Bill, item search is **global** (`ListItems()`),
  not scoped to anything (a sales order has no "company" the way a purchase bill does),
  but the item picker is **disabled until a customer is chosen** (placeholder reads
  "Select a customer first") — rate history (below) needs a customer to look up against.
  `ItemCombobox` is reused as-is with a new `showCompany` flag turned on, so its dropdown
  shows the item's company alongside pack size (needed now that the same item name can
  exist under different companies). **Column order**: Item · Pack Size · GST % · HSN ·
  **Stock · Stock incl. Undelivered** (both read-only, from the selected item) · **Final Rate** (read-only, see below) · **Rate · Qty** (inputs) ·
  **Final Amount** (calculated, shaded band) · info button · delete.
- **Delivered orders are locked down** (edit mode only). The heading gains a
  **`Delivered #N`** badge and, in place of the Mark-delivered button, the line
  "Delivered — only Qty, Rate, and Date can be changed." Customer, the item picker and Pack
  Size all render `disabled`; the per-row delete button and the "Add row" button disappear
  entirely. **Qty, Rate, and Date stay editable**, and "Update order" saves them through
  `UpdateDeliveredSalesOrder`, which re-validates everything else server-side.
- **"Mark delivered"** sits beside the "Edit order" heading on an undelivered order and
  opens the shared `MarkDeliveredDialog` confirm (same wording as the `/orders` list). It's
  a direct write that bypasses the form's Save flow and the unsaved-changes guard: on
  confirm the badge, the lockdown, the updated Date (now today — see `docs/DATA_MODEL.md`)
  and a "Order marked delivered as #N." message all appear in place without navigating
  away. There is no un-mark — delivery is one-way. The same button/dialog is also offered
  from the order's read-only detail view (`SavedOrders.tsx`'s `OrderDetail`).
- **Final Rate** (2026-11-26, muted, read-only, between Stock incl. Undelivered and Rate): the item's latest purchase-bill final rate
  + markup, 2 dp, INR; a small `+N%` shows under it when a markup applied; `—` if the item has no purchase bill. Display-only — not saved
  on the order or in any export. Markup = the item's own % → else its company's % → else none (an item at 0 cancels the company's).
- **Stock / Stock incl. Undelivered** (2026-10-29): on-hand quantity for the selected item —
  total purchased minus delivered orders / minus all orders, **derived** (not stored; see `docs/DATA_MODEL.md`'s `items.stock` note), already
  present on every cached item so it needs no extra fetch. The cached item list is
  re-fetched after a successful save so Stock stays current for the rest of the session
  (e.g. adding the same item to a second order right after). No validation blocks
  entering a Qty larger than Stock — it's shown for reference only.
- **Rate prefill + history**: selecting an item fetches its full rate history across
  every customer (`GetItemRateHistory`, not customer-scoped) and caches it on the line;
  **Rate** is prefilled by filtering that cached array client-side for the chosen
  customer's newest entry (blank if none). The **info** button opens the generalized
  `RateHistoryDialog` (see below), prefiltered to the current line's customer's city and
  customer. Changing the order's Customer afterward re-derives every line's Rate from the
  already-cached history — no new fetch. Prefill fires once, at the moment the item is
  picked. This lookup is **derived from past orders**, not a separate table — see
  `docs/DATA_MODEL.md`.
- **The generalized `RateHistoryDialog`** (new — see DECISIONS.md) is one component
  reused from three places: the Add/Edit Order info button above (prefiltered to the
  current line's city/customer), a new **Rate history** button on the Items master list
  (between Edit and Delete; opens at City=All/Customer=All — the full cross-customer
  history for that item), and a new info button per line on the order detail view
  (`SavedOrders.tsx`'s `OrderDetail`; prefiltered to that order's city/customer). It shows
  four columns — **City · Customer · Date · Rate** — always visible regardless of filter
  state, with two independent `Select` filters (City, Customer; both default to "All").
  Picking a City narrows the Customer dropdown to customers in that city; if the
  currently-selected Customer falls outside a newly-picked City, it resets to "All" rather
  than pointing at a no-longer-listed option. Two empty states: no history at all for the
  item, or none matching the current filters.
- **Changing the customer after lines already have items** prompts (controlled
  `AlertDialog`): **Cancel** (reverts the picker to the original customer), **Keep
  current rates** (applies the new customer, leaves every line's Rate untouched), or
  **Recalculate rates** (applies the new customer, then re-runs the rate-history lookup
  for every filled line and re-prefills Rate from it). Quick-adding a brand-new customer
  goes through the same prompt.
- **Final Amount** = Rate × Qty × Pack Size (`calcOrderLine`, `src/lib/salesOrder.ts` —
  mirrors `calcLine`'s "one shared formula" convention). **Totals row** sums only Qty and
  Final Amount, per the client's ask.
- **Add new item on the fly** (`NewItemDialog`, reused as-is): since there's no header
  company to default to, `defaultCompany` is `null` — the user must pick one for a
  brand-new item, same dialog Add Purchase Bill uses.

### View/Edit Orders (`/orders`, `/orders/:id`) — top-nav "View/Edit Orders" (third piece of the Order Book)
- **Open order is in the URL** (2026-10-14): `/orders/:id` shows that order's detail (any status), `/orders` the list; row click / Back / delete just `navigate`. Lets the Dashboard deep-link. Unknown id → list.
- `src/pages/SavedOrders.tsx`. A near-verbatim structural copy of `SavedBills.tsx`:
  **list → detail**, single page. Loads all orders via `ListSalesOrders` on mount
  (`refresh()` reused after a delete).
- **List**: a card with a table of orders — columns **Customer · Date · Qty · Final
  Amount**. **Default sort: Date, newest first**; every column header is a
  `SortableHeader`. Above the table: a **search box** (customer name only), a **"Delivered
  only" `Switch`**, and a **`DateRangeFilter`** (same inclusive/end-of-day behavior as
  View/Edit Bills).
  - The **"Delivered only" toggle is exclusive**: off (the default) shows only undelivered
    orders, on shows only delivered ones. Because every visible row therefore has the same
    status, there's no Status column — instead the two modes differ:
    - **off (pending)**: each row ends with an inline **mark-delivered icon button**.
    - **on (delivered)**: a leading sortable **Delivery #** column, and no action button
      (there's nothing left to do to a delivered order from the list).
  - **Marking delivered is one-way and confirmed**: the icon button opens a
    `MarkDeliveredDialog` (shared with the edit page) spelling out that the order gets the
    next delivery number and can't be moved back to pending. On confirm the list refreshes
    and the order moves to the other side of the toggle.
- **Detail**: clicking a row swaps in a read-only view — "Back to all orders" plus **Copy
  Order Image**, **Download Excel**, **Download PDF**, (Mark delivered, if pending),
  **Edit order** and **Delete** actions, a header card ("Order #{id}" + a **`Delivered
  #N`** or **`Pending`** badge / "{customerName} · {date}"), and a display-only line-items
  grid (Item · Qty · Pack Size · GST % · HSN · Rate · Final Amount · info button, footer
  Totals row for Qty and Final Amount). The trailing **info button** per line opens the
  generalized `RateHistoryDialog`, prefiltered to the order's city/customer — its history
  is eagerly fetched once per distinct item on mount (small, bounded line count), so the
  dialog opens instantly. **No Stock column here** — Stock is a live decision-support
  figure for placing a *new* order, not a fact about a saved one. Every action stays
  available on a delivered order, including Delete; the exports are identical either way
  (**no delivery number in the customer-facing image/Excel/PDF** — it's an in-app
  identifier).
  - **Edit order** → navigates to `/orders/:id/edit` (the same `AddOrder.tsx` form in
    edit mode).
  - **Delete** → a controlled `AlertDialog` confirm → `DeleteSalesOrder` → back to the
    list (refreshed). Line items are removed by the DB cascade. Because Stock and rate
    history are both derived live from `sales_order_items`, deleting (or later editing)
    an order is automatically reflected everywhere else that reads them — nothing to
    invalidate or resync.

### Items (`/items`) — item master
- An untitled company-scoped add card (**Company, Item, Tax Name (optional), Markup % (optional), Pack Size, GST %, HSN** + Add; Tax Name is also a table column and a field in New/Edit Item dialogs — info-only, not used in any export),
  and a card whose header is just the search box and the item count, over the items table (Company / Item / Pack Size / GST % / HSN /
  **Markup % · Stock · Stock incl. Undelivered** + **Actions**; Tax Name sits after Item). The Markup % column shows the item's own value, or the
  company's in muted text when inherited; the New/Edit Item dialogs label it "blank uses the company's N%". Pack Size / GST % / HSN use `NumberInput` (no spinner); same
  in the on-the-fly `NewItemDialog`.
- **Stock** (delivered orders only) and **Stock incl. Undelivered** (all orders) are current on-hand quantities — total purchased minus sold, **derived**
  on every read (not a stored column; see `docs/DATA_MODEL.md`), sortable like every
  other column.
- **Search box** (item or company name) + **sortable headers** (`useTableSort`, default by
  company). Each row has **Edit** (`EditItemDialog` — prefilled, can move the item to another
  company), **Rate history** (opens the generalized `RateHistoryDialog` at City=All/
  Customer=All — the full cross-customer history for that item; fetched lazily on click,
  not pre-fetched for every row, since this page can list ~100 items — see DECISIONS.md),
  and **Delete** (controlled `AlertDialog`; backend refuses if bill lines reference it).

### Companies (`/companies`) — company master
- A live company count, an "Add company" card (**Company name** + optional **Markup %** + Add), and a
  card with the companies table (Company + sortable **Markup %** + **Actions**; Markup % is also a field in the New/Edit Company dialogs). Built with shadcn
  `Card`/`Input`/`Label`/`Button`/`Table`.
- **Search box** (by name) + a **sortable** Company header. Each row has **Edit**
  (`EditCompanyDialog` rename) and **Delete** (controlled `AlertDialog`; backend refuses if items
  or bills reference it).
- Companies are also pickable/creatable inline on the bill header via `CompanyCombobox` +
  `NewCompanyDialog` (see Add Purchase Bill).

### Customers (`/customers`) — customer master (first piece of the Order Book / Sales feature)
- `src/pages/Customers.tsx`. Same Companies/Items master pattern: an untitled add card, and
  a card whose header is the search box + customer count, over the customers table.
- **Add customer** — a responsive grid (`grid gap-3 sm:grid-cols-2 lg:grid-cols-3`) of all
  9 fields (Name, Nick Name, Mobile, Address 1, Address 2, City, State, Pincode, GSTIN).
  **Only Name and City are required** — Add stays disabled until both are filled; every
  other field can be left blank and filled in later via Edit. **State** is a
  type-to-filter combobox (`StateCombobox`, mirrors `CompanyCombobox`'s interaction —
  same as the Company/Item pickers on Add Purchase Bill) populated from the fixed
  `INDIAN_STATES` list (`@/lib/indianStates`) — not free text, and not a plain dropdown.
  **Mobile** uses `MobileInput` (digits only, capped at 10 characters); if a partial
  number is entered, Add/Save is disabled and an inline "Mobile number must be 10
  digits." error shows (empty stays valid — mobile is optional).
  **Reminder days** (2026-12-10, issue #10) is a 10th, optional `NumberInput` (placeholder
  "Standard"; digits only): blank or a whole number ≥ 1, else "Reminder days must be at least
  1." and Add/Save disabled (`reminderDaysValid` in `@/lib/lapsedCustomers`). Same field in
  `EditCustomerDialog`. It drives the Dashboard lapsed-customers card (see Dashboard).
  **Notes** (2026-12-11, issue #12) is an 11th, optional field: a full-width multi-line
  `Textarea` (`@/components/ui/textarea`, 3 rows, Enter makes a new line, `maxLength` 500 =
  `NOTES_MAX` in `@/lib/customers`, with a small right-aligned "n/500" counter under it).
  It never affects Add/Save validation. Same field in `EditCustomerDialog` (both modes, full
  width, prefilled when editing).
- **Customers table** columns: **Name · Nick Name · Address · City · State · Pincode ·
  GSTIN · Mobile · Reminder days (right-aligned, blank when not set) · Notes · Actions** — every field is shown; **Address1 and Address2 are merged
  into one Address column** (comma-joined, skipping the join if Address 2 is blank) rather
  than two separate columns. **Notes** is one line, cut off with "…" (`truncate`, max width),
  with the full text on hover (native `title` tooltip). Search (`filterCustomers` in
  `@/lib/customers`) matches name, nick name, city, mobile, GSTIN, or notes. Every
  column except Address and Notes is sortable (`useTableSort`/`SortableHeader`, same as
  Items/Companies).
- Each row has **Edit** (`EditCustomerDialog` — same 9-field grid + State picker) and
  **Delete** (controlled `AlertDialog`; backend refuses if any sales order still uses it).
- **`EditCustomerDialog` doubles as the quick-add dialog** on Add Order's
  `CustomerCombobox`: passing `customer={null}` switches it to create mode (title/button
  read "Add customer", Name seeded from whatever was typed in the combobox, `AddCustomer`
  instead of `UpdateCustomer`) — same 9-field form and Name+City requirement either way.

### Reports (`/reports`) — top-nav "Reports"
- **View (2026-10-30):** Purchase Summary, Stock Report, Sales Report (formerly Order Report) and Print Delivered Orders each
  have an outline **View** button beside Download (disabled on the same conditions). It swaps the
  page for a full-page view — `← Back` (left), the report title + one-line summary (filter/range/
  as-of date, counts), **Download Excel/PDF** (right) — held as `view` state in `Reports` so Back
  restores every filter and open row. The three tables (`ReportTable`) show exactly the Excel's
  columns and bold Totals row (definitions in `@/lib/reportColumns`, mirroring the Go writers;
  sticky header + Totals, horizontal scroll). The Totals row shows only when a column defines a
  total (`hasTotalsRow`): **the Sales Report has none since 2026-12-10 (issue #10)**, matching
  its Excel; Purchase Summary and Stock Report keep theirs. Print Delivered Orders shows the PDF inline in an
  `<iframe>` via a Blob URL (`DeliveredOrdersPdfPreview`, Go `PreviewDeliveredOrdersPDF`). Export
  Delivered Orders (zip) has no view. The green **"Saved to …"** line (and red error lines) under a
  report's buttons is cleared by the **next click or keypress anywhere** (document-level capture
  listener in `Reports`), so a stale message never lingers after Back / a filter change / another row;
  a new download sets its own message after the save finishes.
- `src/pages/Reports.tsx`. An **expanding-row list** (2026-10-14; replaced the earlier card
  grid at the client's request) — one line per report inside a single `divide-y rounded-lg
  border` container: icon + title + short description + chevron. Clicking a row expands that
  report's options inline beneath it (**one open at a time**; all collapsed on load; click
  again to collapse). The row is a native `<button aria-expanded>` (local `ReportRow`
  component, not Radix `asChild`). Reports: Purchase Summary, Stock Report, Sales Report,
  Print Delivered Orders, Export Delivered Orders (Excel). A future report is just another
  `ReportRow`. All share one `useEffect` on mount (`ListPurchaseBills`/`ListItems`/
  `ListSalesOrders`, loaded once) but keep separate `busy`/`saved`/`error` state per report
  — held in `Reports()`, so filters/messages survive collapsing and reopening a row.
  (Below, "card" = that report's expanded options panel.)
- **Purchase Summary card:** icon + title/description, a **`DateRangeFilter`** (empty = "all
  bills", same semantics as the View/Edit Bills filter — no separate "download all" toggle), a
  live preview line ("N lines across M bills · ₹total", recomputed as the range changes), and a
  **Download Excel** button (disabled while loading/saving or when the range matches zero
  bills, showing "No purchase bills in this range." instead).
- **Data flow:** loads all bills via `ListPurchaseBills`, filters by the chosen range using the
  same inclusive/end-of-day logic as `SavedBills.tsx`, flattens every remaining bill's lines
  into one row per line (computing GST/totals via the shared **`calcLine`**, never re-derived),
  sorts chronologically (date asc, then bill number), and calls the generated
  `ExportPurchaseSummary(rows, defaultFilename)` binding. That Go method opens a native **Save
  File** dialog and writes the `.xlsx` (backed by `internal/reports` + `excelize`) — Go never
  computes report math, only lays out finished numbers. Feedback mirrors other pages:
  `text-emerald-600` "Saved to …" on success, `text-destructive` on error, silent no-op if the
  save dialog is cancelled.
- **The workbook itself:** real typed cells, not text — Date is a genuine Excel date
  (`dd-mmm-yy` custom format, sortable); money columns (Tax Value, D Value, GST Amount, Tax
  Bill Amount, Bill Value, Billing/Final Rate, Discount) are `#,##0.00`; quantity/rate-support
  columns (Pack Size, Tax Qty, D Qty, GST %) are `0.00`; HSN is a plain integer. Header row is
  bold, frozen, and auto-filtered; a bold **Totals** row sums Tax Qty, Tax Value, D Qty,
  D Value, GST Amount, Tax Bill Amount, Bill Value, and Discount — mirroring the footer Totals
  row on the Add/View Bill line-items grid.

- **Stock Report card:** icon + title/description, a single **as-of-date** control (text
  input + calendar-icon `Popover`, `mode="single"` — the same dd-mmm-yy text+calendar pattern
  Add Purchase Bill/Add Order use for their header date, built inline here rather than as a
  shared component since there's only this one consumer; see DECISIONS), defaulting to today.
  A live preview line ("N items · stock as of dd-mmm-yy", or "Enter a valid date." while the
  typed text doesn't parse), and a **Download Excel** button (disabled while loading/saving,
  when the date is invalid, or when there are no items).
  - **Data flow:** for every item (`ListItems()`, already Company→Item ordered), sums
    `taxQty + dQty` from every purchase-bill line (`ListPurchaseBills()`) and `qty` from every
    sales-order line (`ListSalesOrders()`) whose **parsed** date is ≤ the chosen as-of date
    (end-of-day), then subtracts sold from purchased per item — the same formula as the live
    "today" Stock column on the Items page, just re-derived per item for an arbitrary date
    (dates can't be filtered in SQL; see DECISIONS). Calls `ExportStockReport(rows, asOfDate,
    filename)`; filename is `Stock Report (as of dd-mmm-yy).xlsx`.
  - **The workbook:** a merged, bold, centered title row ("Stock Report — as of dd-mmm-yy")
    above the header (so header is row 2, data from row 3). Columns (2026-10-13): **Company ·
    Item · Pack Size · HSN · GST % · Quantity · Final Rate · Billing Rate · P&L · GST Value**
    ("Quantity" was "Stock"). Pack Size/HSN/Quantity are plain whole-number cells (`0`), GST %
    a real Excel percentage (`0%`, stored as a fraction like the other reports), the rate/P&L/GST Value columns `#,##0.00`; header frozen, autofilter on the
    header row only. A bold **Totals** row sits directly under the data (outside the
    autofilter range) summing **Quantity, P&L and GST Value**; rates/pack sizes aren't totaled.
    **Column widths are fitted to the data** (2026-10-13, client ask): each column is as wide
    as its longest header (+ filter-arrow room), value or bold Totals cell, +2 padding —
    estimated in `stockColWidths` since Excel can't auto-fit on write. Stock Report only; the
    other reports keep their fixed 14/22 widths.
  - **New columns' data:** Final/Billing Rate come from the item's **latest purchase-bill
    line on or before the as-of date** (via `calcLine`); **P&L** = Pack Size × Quantity ×
    Final Rate; **GST Value** = Quantity × Billing Rate. See DECISIONS.

- **Sales Report card** (renamed from "Order Report" 2026-11-26; code identifiers keep the `order` naming): icon + title/description, a **delivery-status** `Select` (All
  orders / Delivered only / Pending only — a new three-way control; the existing
  `SavedOrders.tsx` "Delivered only" `Switch` is binary and can't express "All," see
  DECISIONS) next to a **`DateRangeFilter`** (same empty-range-means-all convention as
  Purchase Summary). Beneath them (2026-12-10, issue #8) a **Delivery #** From / To pair of
  `DeliveryNoCombobox`es (the same type-or-pick boxes as the Delivered Orders cards' "By
  delivery no." mode, placeholders "From (first)" / "To (last)"; blank = open-ended). Unlike
  those cards there is no By date / By delivery no. toggle: all three filters always apply
  together. An unknown number or From after To shows the red field error, the preview line
  says "Fix the delivery numbers above." and View / Download Excel are disabled. A live
  preview line ("N lines across M orders · ₹total", or "No orders match this filter."), and a
  **Download Excel** button (disabled while loading/saving or when the filtered row-set is
  empty). The View summary and the filename include the range (`#90 to #95`, `#90 onwards`,
  `up to #95`), e.g. `Sales Report - Delivered (#90 to #95, 01-Oct-26 to 29-Oct-26).xlsx`.
  - **Data flow:** loads all orders via `ListSalesOrders()`, filters by `inRange` (date) AND
    the delivery-status match AND the Delivery # range (`filterSalesReportOrders` in
    `lib/salesReport.ts`), sorts the **filtered orders** (not the flattened rows) by
    parsed date ascending with `id` as the tie-break (orders have no bill-number-style human
    identifier), then flattens each order's lines into one `reports.OrderReportRow` per line (with the item's **Company**, looked up from the loaded item master)
    — reusing `calcOrderLine`/`effectivePackSize` from `lib/salesOrder.ts` for Final Amount,
    never re-derived. Calls `ExportOrderReport(rows, filename)`; filename is `Sales Report
    (All).xlsx` / `Sales Report (dd-mmm-yy to dd-mmm-yy).xlsx`, with a `- Delivered`/
    `- Pending` suffix when the filter isn't "All."
  - **The workbook:** bold frozen header (row 1) — Date/Customer/City/**Company**/Item/Pack Size/GST %/
    HSN/Qty/Rate/Final Amount/Delivered?/Delivery #; Date is a real typed date cell, GST % a
    real percentage cell, money columns `#,##0.00`, **Pack Size and Qty are whole numbers
    (`0`, no decimals)** — matches `fmtQty`/the app's "quantities are always whole" rule,
    same as Purchase Summary's Pack Size/Tax Qty/D Qty columns — Delivered? a plain
    "Yes"/"No" text cell, Delivery # blank (not `0`) for pending lines. **No Totals row**
    (removed 2026-12-10, issue #10, at the client's request; it used to sum Qty and Final
    Amount). The sheet ends at the last line, and the on-screen View has none either.

- **Print Delivered Orders card:** icon (`Printer`) + title/description, a
  **`DateRangeFilter`** (same empty-range-means-all convention as every other card). A
  live preview line ("N orders ready to print", or "No delivered orders in this range.")
  and a **Download PDF** button (disabled while loading/saving or when there are no
  matching orders) — **PDF only, no Excel option**, per the client's explicit ask.
  - **Data flow:** filters `orders` to `delivered && inRange(...)`, sorts by **delivery
    number ascending** (not order id — confirmed with the client; see DECISIONS), and
    builds one `reports.DeliveredOrdersPrintEntry` per order via `toOrderExportData`
    (`lib/salesOrder.ts` — the same shaping `SavedOrders.tsx`'s own Download Excel/PDF
    use). Calls `ExportDeliveredOrdersPDF(entries, filename)`; filename is `Delivered
    Orders (All).pdf` / `Delivered Orders (dd-mmm-yy to dd-mmm-yy).pdf`.
  - **The PDF:** one A4 document with every order rendered as the same
    Qty/Item/Unit/Rate/Amount table `WriteOrderPDF` already draws (gross Total, then
    "Less"/"Add" deduction lines and a net Total when a line had a custom pack size), but
    **uncolored** (no yellow fill — plain black borders) and **horizontally centered** on
    the page, each headed by a bold, larger **"Order #N"** line above its table (N = the
    delivery number). As many tables are packed per page as fit vertically; a table that
    wouldn't fully fit starts a fresh page rather than being split — the sequence itself
    is never reordered across the page break.

### Settings (`/settings`) — top-nav "Settings" (right-aligned group)
- `src/pages/Settings.tsx`. Sections: **Database**, **Backups** (below), **Updates**.
- **Backups** card (2026-10-30): the backup folder in the same monospace box as the DB path with a
  "Default" pill when not customized, "N backups · latest <file> (dd-mmm-yy)" (or "No backups yet."),
  **Change folder…** (native folder picker → saved, then a backup check runs against it) and
  **Use default** (disabled while already default), plus a red "Last backup attempt failed: …" line
  if the last automatic attempt errored. No manual "Back up now".
- **Database** section:
  - **Current location** — `GetDatabasePath()` shown in a monospace box (dir muted, filename
    emphasized).
  - **Open existing database…** (`OpenExistingDatabase`) and **Create new database…**
    (`CreateNewDatabase`) — native Wails file dialogs (filter `*.db`). On a successful, non-
    cancelled choice the app **reloads** (`window.location.reload()`) so every page re-fetches
    against the new DB. Cancel = no-op.
  - **Danger zone — Wipe database** — destructive `Button` opens a **controlled** `AlertDialog`
    (not a Radix `asChild` trigger — see the React-18 ref note in `DECISIONS.md`); confirming
    calls `WipeDatabase()` then reloads.
  - A `busy` flag disables the buttons during a call; errors render in `text-destructive`.
- **Updates** (second section, same page): shows the running version (`GetAppVersion`); a
  **Check for Updates** button (`CheckForUpdate`) reports either "You're up to date" or an
  "Update available: vX.Y.Z" panel with the release notes and a **Download & Install**
  button (`DownloadAndInstallUpdate`). Clicking Download & Install shows an immediate
  status line ("Downloading and installing… the app will restart automatically") since a
  successful call ends with the app quitting itself — there's no further success message
  to show, just the window closing and reopening. Errors render `text-destructive`, same
  as Database.
- **Update prompt on launch** (issue #6, `components/UpdatePrompt.tsx`, app-wide): once per
  launch the app silently runs the same check. Only when a newer release exists, a modal
  `AlertDialog` shows **"Update available: vX.Y.Z"**, "(you have vA.B.C)", the release notes
  in a scrollable box, and two buttons: **Remind me later** (outline, just closes) and
  **Download & Install** (primary). Download & Install shows the same green status line as
  Settings, or the error in red, inside the dialog. The dialog can't be dismissed while
  installing. Up to date, offline or an error shows nothing.

## Open decisions
_None blocking._

- **Delivered-order selector (2026-10-13, shared by Print Delivered Orders and Export
  Delivered Orders (Excel)):** `DeliveredOrderSelector` — a "By date | By delivery no."
  toggle (default By date). Date mode = `DateRangeFilter`. Delivery-no. mode = two
  `DeliveryNoCombobox`es (From / To): dropdown lists *every* delivery number (scrollable)
  and narrows as you type; **blank = open-ended** (blank From = from #1, blank To = through
  the last); typing a number that doesn't exist turns the field red with "No such delivery
  number", "End is before start" flags To < From, and Download is disabled until valid.
  Selection logic lives in `lib/deliveredOrders.ts`.
- **Export Delivered Orders (Excel) card:** icon `Archive`, same selector, "N Excel files
  ready to export", **Download ZIP**. One `.xlsx` per delivered order — built by the very
  same `WriteOrderExcel` layout as the order view — named with `orderExportFilename`
  (`{3-digit delivery no.} {nickname} {dd-mmm-yy}.xlsx`), bundled into one zip.
- **Delivered Orders PDF changes (2026-10-13):** table titles now read `#N` (no "Order"
  word); the Item column is fitted to the widest item name in that PDF (header bar and
  deduction labels still fit), tables remain page-centered so the left margin grows.

- **Rate History dialog scrolls (2026-10-14):** `RateHistoryDialog` is capped at
  `max-h-[85vh]`; title + City/Customer filters stay fixed, the table body scrolls and the
  column header is sticky. `Table` gained an optional `containerClassName` so the dialog can
  make the table's own container the scroller (its default `overflow-x-auto` wrapper would
  otherwise break `sticky`).

### Add Order: below-cost warning
- A line row whose Rate is lower than its Final Rate is outlined in red (live as Rate is typed or prefilled; also on edit order). No border without a Rate or a Final Rate. Save is not blocked.
