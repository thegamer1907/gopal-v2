// Example demo script (see README.md): a working reference for the patterns, and a UI
// regression test that every PR runs. Not tied to an issue.
export const screens = [
    {
        name: 'Items: search',
        route: '/items',
        async show(page, expect) {
            // List screens have an add form above the search box: target the search box.
            await page.getByPlaceholder('Search item or company…').fill('Rusk');
            await expect(page.getByRole('cell', {name: 'Rusk 300g', exact: true})).toBeVisible();
            await expect(page.getByText('1 item', {exact: true})).toBeVisible();
        },
    },
    {
        name: 'Add Order: customer and item picked',
        route: '/orders/new',
        async show(page, expect) {
            // Pickers: type, then click the option (a button starting with the name).
            await page.getByPlaceholder('Search customer by name, nickname, or city…').fill('Agarwal');
            await page.getByRole('button', {name: /^Agarwal General Store/}).click();
            const item = page.getByPlaceholder('Search item…').first();
            await item.fill('Masala');
            await page.getByRole('button', {name: /^Masala Peanuts 200g/}).click();
            await expect(item).toHaveValue(/Masala Peanuts 200g/);
        },
    },
];
