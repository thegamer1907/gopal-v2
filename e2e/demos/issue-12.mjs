// Demo for issue #12: Add optional Notes field to Customers master.
// Seed data: Agarwal General Store has a long test note (seed.AgarwalNotes); the other
// customers have none. Nothing here saves, so later scripts see the same seed data.
const AGARWAL_NOTES =
    'Test note: prefers delivery before 11 am, pays by cheque every Monday. Ask for the godown key at the back gate.';

export const screens = [
    {
        name: 'Customers: Notes column',
        route: '/customers',
        async show(page, expect) {
            const agarwal = page.getByRole('row', {name: /Agarwal General Store/});
            await expect(agarwal).toBeVisible();
            // The change: a Notes column, one line per row, full text on hover; a Notes box in the add form.
            await expect(page.getByTestId('customer-notes-header')).toBeVisible();
            const cell = agarwal.getByTestId(/^customer-notes-\d+$/);
            await expect(cell).toHaveText(AGARWAL_NOTES);
            await expect(cell).toHaveAttribute('title', AGARWAL_NOTES);
            await expect(cell).toHaveClass(/truncate/);
            await expect(page.getByTestId('customer-notes')).toBeVisible();
            await expect(
                page.getByRole('row', {name: /Bansal Kirana Store/}).getByTestId(/^customer-notes-\d+$/),
            ).toHaveText('');
        },
    },
    {
        name: 'Customers: search finds notes',
        route: '/customers',
        async show(page, expect) {
            await page.getByPlaceholder('Search customers…').fill('cheque');
            // The change: "cheque" is only in Agarwal's notes, so only that customer is listed.
            await expect(page.getByText('1 customer', {exact: true})).toBeVisible();
            await expect(page.getByRole('row', {name: /Agarwal General Store/}).getByTestId(/^customer-notes-\d+$/)).toBeVisible();
        },
    },
    {
        name: 'Edit customer: Notes filled in',
        route: '/customers',
        async show(page, expect) {
            await page.getByRole('button', {name: 'Edit Agarwal General Store'}).click();
            await expect(page.getByRole('dialog')).toBeVisible();
            await expect(page.getByTestId('edit-customer-notes')).toHaveValue(AGARWAL_NOTES);
        },
    },
    {
        name: 'Add Order: new customer with Notes',
        route: '/orders/new',
        async show(page, expect) {
            await page.getByPlaceholder('Search customer by name, nickname, or city…').fill('Demo Notes Store');
            await page.getByRole('button', {name: /as new customer/}).click();
            await expect(page.getByRole('dialog')).toBeVisible();
            // The change: the quick-add dialog has an empty Notes box (Enter makes a new line).
            const notes = page.getByTestId('edit-customer-notes');
            await expect(notes).toHaveValue('');
            await notes.fill('Test note: new shop\nCall before delivery');
            await expect(notes).toHaveValue('Test note: new shop\nCall before delivery');
        },
    },
];
