// Demo for issue #10: Remove Totals row from Sales Report (+1 more: per-customer Reminder days).
// Seed data: every customer has orders. Chaudhary Provisions last ordered 12 days ago with
// Reminder days 10 (due, listed); Dixit Super Mart last ordered 2 days ago with Reminder days 7
// (not due, so no longer on the Dashboard card). The other customers have blank Reminder days.
export const screens = [
    {
        name: 'Sales Report View: no Totals row',
        route: '/reports',
        async show(page, expect) {
            await page.getByRole('button', {name: /^Sales Report/}).click();
            await expect(page.getByText(/lines? across \d+ orders?/)).toBeVisible();
            await page.getByRole('button', {name: 'View', exact: true}).click();
            await expect(page.getByRole('columnheader', {name: 'Final Amount'})).toBeVisible();
            // The change: the table ends at the last line, no bold Totals row under it.
            await expect(page.getByTestId('report-table')).toBeVisible();
            await expect(page.getByTestId('report-totals-row')).toHaveCount(0);
            await expect(page.getByRole('cell', {name: 'Totals', exact: true})).toHaveCount(0);
        },
    },
    {
        name: 'Customers: Reminder days column',
        route: '/customers',
        async show(page, expect) {
            const dixit = page.getByRole('row', {name: /Dixit Super Mart/});
            await expect(dixit).toBeVisible();
            await expect(page.getByTestId('customer-reminder-days')).toBeVisible();
            await expect(dixit.getByTestId(/^customer-reminder-days-\d+$/)).toHaveText('7');
            await expect(
                page.getByRole('row', {name: /Chaudhary Provisions/}).getByTestId(/^customer-reminder-days-\d+$/),
            ).toHaveText('10');
        },
    },
    {
        name: 'Edit customer: Reminder days',
        route: '/customers',
        async show(page, expect) {
            await page.getByRole('button', {name: 'Edit Dixit Super Mart'}).click();
            await expect(page.getByRole('dialog')).toBeVisible();
            await expect(page.getByTestId('edit-customer-reminder-days')).toHaveValue('7');
        },
    },
    {
        name: 'Dashboard: Reminder days used',
        route: '/',
        async show(page, expect) {
            await expect(page.getByText("Customers who haven't ordered lately")).toBeVisible();
            await expect(page.getByText(/Bansal/).first()).toBeVisible();
            const card = page.getByTestId('lapsed-customers-card');
            // Chaudhary: 12 days since the last order, past their 10 → listed.
            await expect(card).toContainText('Chaudhary Provisions');
            // Dixit: 2 days since the last order, inside their 7 → not listed yet.
            await expect(card).not.toContainText('Dixit');
            // Blank Reminder days keep the standard rule: Agarwal (ordered today) is still listed.
            await expect(card).toContainText('Agarwal');
        },
    },
];
