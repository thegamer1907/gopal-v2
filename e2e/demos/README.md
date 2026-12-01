# Demo scripts

Every PR that changes the app ships a demo script, `e2e/demos/issue-<N>.mjs`, where N is the issue the PR closes.
CI runs it to take the screenshots the client is sent, so they show the change itself instead of an empty screen.
It is also kept as a UI regression test: every later PR runs every script here.

## How CI uses it (`.github/workflows/ci.yml`, job `e2e-demo`)
1. **After:** the PR's app runs on the fake seed data (`internal/seed/seed.go`). For each screen, CI opens the route,
   calls `show(page, expect)`, and takes the screenshot once `show` returns. **If `show` throws, CI fails**, and
   gopal-bot asks Claude to fix it. A demo that doesn't reach the change never reaches the client.
2. **Before:** the same script runs against `main`, which doesn't have the change. It usually stops at the final
   `expect`, and the screenshot shows the same state without the change. That's the "pehle" picture. Failures
   here are expected and ignored.
3. **Regression:** every other script in this folder runs against the PR's app (no screenshots). A failure means
   the PR broke an earlier feature. Fix the app, or update the old script if the change was intended.

## Template
```js
// Demo for issue #12: <the issue title>.
export const screens = [
    {
        name: 'Add Order: rate below cost', // the caption the client sees ("Ab: …"), short
        route: '/orders/new', // a route from frontend/src/App.tsx (no :id routes)
        async show(page, expect) {
            // Drive the app to the state where the change is visible…
            await page.getByPlaceholder('Search customer by name, nickname, or city…').fill('Agarwal');
            await page.getByRole('button', {name: /Agarwal General Store/}).click();
            // …then prove the change is there. The screenshot is taken after this returns.
            await expect(page.getByTestId('order-line-0')).toHaveClass(/border-destructive/);
        },
    },
];
```
At most 4 screens. Each `show` gets a fresh copy of its route and must finish within 30 s.

Every screen and regression script shares **one page**. If `show` leaves something behind that `open` won't reset
(a faked Go binding, a reload, an app-level dialog), export `async cleanup(page)` on the screen too. It runs after
the screenshot, whether `show` passed or not, and its errors are ignored. `issue-6.mjs` is the example: it fakes a
newer release for the launch update prompt, and its cleanup removes the fake and reloads.

## Rules
- **Use the seed data's names** (`internal/seed/seed.go`): customers "Agarwal General Store", "Bansal Kirana Store",
  "Chaudhary Provisions", "Dixit Super Mart", "Saini Stores"; companies "Sharma Traders", "Gupta Foods Pvt Ltd",
  "Mehta Snacks", "Verma Confectionery", "Kapoor Agencies"; items such as "Masala Peanuts 200g", "Glucose Biscuit 75g",
  "Rusk 300g"; the purchase bill "ST/26-27/101". Don't depend on today's date beyond what the seed gives.
- **End with `expect` on the change itself** (a class, a text, a value, a column header). A script that just opens
  a screen proves nothing.
- **Make "before" show the same moment.** The script also runs on `main`, which has none of your new
  `data-testid`s or elements. So reach the state (pick, type, click) with handles that already exist on `main`, and
  use your new test ids **only in the final `expect`s**. Otherwise the "before" run stops early, and its picture
  isn't comparable. Issue #4's "pehle" showed the prefilled rate instead of the ₹1 typed in "ab". For an unlabelled
  box that already exists, use its position: on Add Order the first line's boxes are item, Qty, Pack Size, Rate,
  so the Rate box is `page.getByRole('row').nth(1).getByRole('textbox').nth(3)` (row 0 is the header). Check the
  order in the component for other screens.
- **Add `data-testid` to the elements you change or add,** and assert on them with `page.getByTestId(…)`. To
  reach the state, prefer `getByRole`, `getByPlaceholder` and `getByText` over CSS classes (see the next rule).
- **App patterns:**
  - **Pickers** (customer, company, item): type into the box, then click the option. Options are buttons whose
    text starts with the name.
  - **Number boxes** (`NumberInput`) have no placeholder: give the ones you touch a `data-testid`.
  - **Dates** are typed as `dd-mmm-yy`.
- Keep it short and deterministic: no `waitForTimeout` beyond a few hundred ms, no randomness.
- You can't run the app in Claude's CI job. Write the script carefully from the components' code; CI runs it and
  reports failures back to you.

## Running one locally
With `wails dev` running on a seeded database (`go run ./cmd/seed -out …`, see `CLAUDE.md`):
```
cd e2e && node plan.mjs --src ../frontend/src --script demos/issue-12.mjs > /tmp/plan.json
LABEL=after PLAN=/tmp/plan.json OUT=/tmp/demo node demo.mjs
```
