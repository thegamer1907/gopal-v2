// Demo for issue #14: Revert Notes field on Customers master and drop the column.
// On main (v0.15.6) the Customers page has a Notes column and Notes boxes; after this
// change they are gone. Nothing here saves, so later scripts see the same seed data.
export const screens = [
    {
        name: 'Customers: no Notes column or box',
        route: '/customers',
        async show(page, expect) {
            await expect(page.getByRole('row', {name: /Agarwal General Store/})).toBeVisible();
            // The change: the table header and the add form have no Notes.
            const header = page.getByTestId('customers-header-row');
            await expect(header).toContainText('Reminder days');
            await expect(header).not.toContainText('Notes');
            const form = page.getByTestId('customer-add-form');
            await expect(form).toContainText('Reminder days');
            await expect(form).not.toContainText('Notes');
            await expect(form.getByRole('textbox', {name: 'Notes'})).toHaveCount(0);
        },
    },
    {
        name: 'Customers: search ignores old notes text',
        route: '/customers',
        async show(page, expect) {
            // "cheque" was only in Agarwal General Store's seed notes on main.
            await page.getByPlaceholder('Search customers…').fill('cheque');
            await expect(page.getByText('No customers match "cheque".')).toBeVisible();
            await expect(page.getByTestId('customers-header-row')).toHaveCount(0);
        },
    },
    {
        name: 'Edit customer: no Notes box',
        route: '/customers',
        async show(page, expect) {
            await page.getByRole('button', {name: 'Edit Agarwal General Store'}).click();
            await expect(page.getByRole('dialog')).toBeVisible();
            const form = page.getByTestId('edit-customer-form');
            await expect(form).toContainText('Reminder days');
            await expect(form).not.toContainText('Notes');
        },
    },
    {
        name: 'Add Order: new customer, no Notes box',
        route: '/orders/new',
        async show(page, expect) {
            await page.getByPlaceholder('Search customer by name, nickname, or city…').fill('Demo Revert Store');
            await page.getByRole('button', {name: /as new customer/}).click();
            await expect(page.getByRole('dialog')).toBeVisible();
            const form = page.getByTestId('edit-customer-form');
            await expect(form).toContainText('Reminder days');
            await expect(form).not.toContainText('Notes');
        },
    },
];
