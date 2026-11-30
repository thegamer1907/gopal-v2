import {parseDate} from '@/lib/date';

// View/Edit Bills list: column order and search/date filtering, kept here so they're testable.

// Left-to-right order of the list table (DECISIONS 2026-11-30): Bill number first.
// SavedBills.tsx renders its headers and cells from this list, so the test on it pins
// what's actually on screen. `key` is also the sort key.
export const billListColumns = [
    {key: 'billNumber', label: 'Bill number', align: 'left'},
    {key: 'date', label: 'Date', align: 'left'},
    {key: 'company', label: 'Company', align: 'left'},
    {key: 'qty', label: 'Qty', align: 'right'},
    {key: 'amount', label: 'Amount', align: 'right'},
] as const;

export type BillListColumnKey = (typeof billListColumns)[number]['key'];

export interface FilterableBill {
    companyName: string;
    billNumber: string;
    date: string;
}

// Search matches company or bill number (case-insensitive); the date range is inclusive,
// either bound optional, and `to` counts as end-of-day.
export function filterBills<B extends FilterableBill>(
    bills: B[],
    search: string,
    range?: {from?: Date; to?: Date},
): B[] {
    const q = search.trim().toLowerCase();
    const from = range?.from;
    const to = range?.to;
    return bills.filter((b) => {
        if (q && !b.companyName.toLowerCase().includes(q) && !b.billNumber.toLowerCase().includes(q)) {
            return false;
        }
        if (from || to) {
            const d = parseDate(b.date);
            if (!d) return false;
            if (from && d < from) return false;
            if (to && d > new Date(to.getFullYear(), to.getMonth(), to.getDate(), 23, 59, 59, 999)) return false;
        }
        return true;
    });
}
