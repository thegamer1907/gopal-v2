// Demo for issue #8: Add Delivery # range filter to Sales Report.
// Seed data: 7 delivered orders get Delivery # 1–7 (oldest first), 3 orders are pending.
// #3–#5 are Chaudhary Provisions, Saini Stores and Dixit Super Mart, two lines each.
export const screens = [
    {
        name: 'Sales Report: Delivery # 3 to 5',
        route: '/reports',
        async show(page, expect) {
            await page.getByRole('button', {name: /^Sales Report/}).click();
            await expect(page.getByText(/lines? across \d+ orders?/)).toBeVisible();
            // New in this change: the Delivery # From / To boxes.
            await page.getByTestId('sales-report-delivery-from').fill('3');
            await page.getByTestId('sales-report-delivery-to').fill('5');
            await page.getByTestId('sales-report-delivery-to').blur();
            await expect(page.getByTestId('sales-report-summary')).toHaveText(/^6 lines across 3 orders/);
        },
    },
    {
        name: 'Sales Report: unknown Delivery #',
        route: '/reports',
        async show(page, expect) {
            await page.getByRole('button', {name: /^Sales Report/}).click();
            await expect(page.getByText(/lines? across \d+ orders?/)).toBeVisible();
            await page.getByTestId('sales-report-delivery-from').fill('999');
            await page.getByTestId('sales-report-delivery-from').blur();
            await expect(page.getByTestId('sales-report-delivery-range')).toContainText('No such delivery number');
            await expect(page.getByTestId('sales-report-summary')).toHaveText('Fix the delivery numbers above.');
            await expect(page.getByRole('button', {name: 'Download Excel'})).toBeDisabled();
        },
    },
];
