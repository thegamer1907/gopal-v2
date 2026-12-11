import {db} from '../../wailsjs/go/models';

// Customer-master helpers for the Customers page.

// filterCustomers is the Customers page search: case-insensitive "contains" across every
// identifying field (name, nick name, city, mobile, GSTIN). Customers have no Notes any more
// (reverted in issue #14), so there is nothing else to match.
export function filterCustomers(customers: db.Customer[], search: string): db.Customer[] {
    const q = search.trim().toLowerCase();
    if (!q) return customers;
    return customers.filter((c) =>
        [c.name, c.nickName, c.city, c.mobile, c.gstin].some((f) => f.toLowerCase().includes(q)),
    );
}
