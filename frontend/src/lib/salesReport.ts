import type {DateRange} from 'react-day-picker';
import {formatDate} from '@/lib/date';
import {deliveryNoRangeErrors, inDateRange} from '@/lib/deliveredOrders';

// Which orders the Sales Report (Reports → Sales Report) covers. All three filters are
// AND-ed: order date range, delivery status, and an inclusive Delivery # range (From/To
// typed text; blank = open-ended on that side). Used by both View and Download Excel.

export type DeliveryFilter = 'all' | 'delivered' | 'pending';

export const deliveryFilterLabel: Record<DeliveryFilter, string> = {
    all: 'All orders',
    delivered: 'Delivered only',
    pending: 'Pending only',
};

export interface SalesReportFilter {
    range: DateRange | undefined;
    status: DeliveryFilter;
    from: string; // Delivery # From (typed text)
    to: string; // Delivery # To (typed text)
}

export const emptySalesReportFilter: SalesReportFilter = {range: undefined, status: 'all', from: '', to: ''};

export function matchesDelivery(order: {delivered: boolean}, filter: DeliveryFilter): boolean {
    if (filter === 'all') return true;
    return filter === 'delivered' ? order.delivered : !order.delivered;
}

export function hasDeliveryNoRange(f: Pick<SalesReportFilter, 'from' | 'to'>): boolean {
    return f.from.trim() !== '' || f.to.trim() !== '';
}

// Only delivered orders have a Delivery #, so once either end is set a pending order never
// matches. Both ends blank = no Delivery # filter at all.
export function inDeliveryNoRange(order: {delivered: boolean; deliveryNo: number}, from: string, to: string): boolean {
    if (!hasDeliveryNoRange({from, to})) return true;
    if (!order.delivered) return false;
    const lo = from.trim() ? Number(from) : -Infinity;
    const hi = to.trim() ? Number(to) : Infinity;
    return order.deliveryNo >= lo && order.deliveryNo <= hi;
}

export function salesReportErrors(f: SalesReportFilter, options: number[]): {from: string; to: string} {
    return deliveryNoRangeErrors(f.from, f.to, options);
}

export function salesReportValid(f: SalesReportFilter, options: number[]): boolean {
    const e = salesReportErrors(f, options);
    return !e.from && !e.to;
}

// Orders matching every filter; none when the Delivery # range is invalid (unknown number,
// or From after To), so View/Download stay disabled.
export function filterSalesReportOrders<T extends {date: string; delivered: boolean; deliveryNo: number}>(
    orders: T[],
    f: SalesReportFilter,
    options: number[],
): T[] {
    if (!salesReportValid(f, options)) return [];
    return orders.filter(
        (o) => inDateRange(o, f.range) && matchesDelivery(o, f.status) && inDeliveryNoRange(o, f.from, f.to),
    );
}

// "#90 to #95" / "#90 onwards" / "up to #95"; '' when no Delivery # range is set.
export function deliveryNoRangeLabel(f: Pick<SalesReportFilter, 'from' | 'to'>): string {
    const from = f.from.trim();
    const to = f.to.trim();
    if (from && to) return `#${from} to #${to}`;
    if (from) return `#${from} onwards`;
    if (to) return `up to #${to}`;
    return '';
}

// e.g. "Sales Report - Delivered (#90 to #95, 01-Oct-26 to 29-Oct-26).xlsx",
// "Sales Report (All).xlsx".
export function salesReportFilename(f: SalesReportFilter): string {
    const suffix = f.status === 'delivered' ? ' - Delivered' : f.status === 'pending' ? ' - Pending' : '';
    const parts: string[] = [];
    const nos = deliveryNoRangeLabel(f);
    if (nos) parts.push(nos);
    if (f.range?.from) {
        const from = formatDate(f.range.from);
        const to = f.range.to ? formatDate(f.range.to) : from;
        parts.push(`${from} to ${to}`);
    }
    return `Sales Report${suffix} (${parts.length ? parts.join(', ') : 'All'}).xlsx`;
}
