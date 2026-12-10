// Demo for issue #4: red border on the Add Order row when Rate is below Final Rate.
export const screens = [
    {
        name: 'Add Order: rate below Final Rate',
        route: '/orders/new',
        async show(page, expect) {
            await page.getByPlaceholder('Search customer by name, nickname, or city…').fill('Agarwal');
            await page.getByRole('button', {name: /^Agarwal General Store/}).click();
            const item = page.getByPlaceholder('Search item…').first();
            await item.fill('Masala');
            await page.getByRole('button', {name: /^Masala Peanuts 200g/}).click();
            const row = page.getByTestId('order-line-0');
            const rate = page.getByTestId('order-rate-0');
            // Picking the item fetches its rate history and then prefills Rate with this
            // customer's last rate (7.5 in the seed), overwriting anything typed before it
            // lands. Wait for it, or a fast fill('1') below gets replaced by 7.5 (above cost).
            await expect(rate).toHaveValue('7.5');
            // Far above any Final Rate: no border.
            await rate.fill('1000');
            await expect(row).not.toHaveAttribute('data-below-cost', 'true');
            // Below cost: red border.
            await rate.fill('1');
            await expect(row).toHaveAttribute('data-below-cost', 'true');
            await expect(row).toHaveClass(/outline-red-500/);
        },
    },
];
