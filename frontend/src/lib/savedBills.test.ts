import {describe, expect, it} from 'vitest';
import {billListColumns, filterBills} from '@/lib/savedBills';

const bill = (companyName: string, billNumber: string, date: string) => ({companyName, billNumber, date});

describe('billListColumns', () => {
    it('reads Bill number, Date, Company, Qty, Amount', () => {
        expect(billListColumns.map((c) => c.label)).toEqual(['Bill number', 'Date', 'Company', 'Qty', 'Amount']);
    });
});

describe('filterBills', () => {
    const bills = [bill('Acme', 'B-1', '05-Jan-26'), bill('Zed', 'X-9', '20-Feb-26')];

    it('searches company and bill number', () => {
        expect(filterBills(bills, 'acme')).toHaveLength(1);
        expect(filterBills(bills, 'x-9')[0].companyName).toBe('Zed');
        expect(filterBills(bills, '')).toHaveLength(2);
    });

    it('filters by inclusive date range', () => {
        const r = {from: new Date(2026, 0, 1), to: new Date(2026, 0, 5)};
        expect(filterBills(bills, '', r).map((b) => b.billNumber)).toEqual(['B-1']);
    });
});
