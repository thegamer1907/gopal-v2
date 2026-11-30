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

describe('filterBills date edges', () => {
    const bills = [
        bill('Acme', 'B-1', '05-Jan-26'),
        bill('Acme', 'B-2', '06-Jan-26'),
        bill('Zed', 'X-9', '20-Feb-26'),
        bill('Old', 'L-1', '05-Jan-2026'), // legacy dd-mmm-yyyy still parses
        bill('Bad', 'Q-1', 'not a date'),
    ];
    const nums = (bs: {billNumber: string}[]) => bs.map((b) => b.billNumber);

    it('includes bills on both boundary days', () => {
        const r = {from: new Date(2026, 0, 5), to: new Date(2026, 0, 6)};
        expect(nums(filterBills(bills, '', r))).toEqual(['B-1', 'B-2', 'L-1']);
    });

    it('works with only a start or only an end', () => {
        expect(nums(filterBills(bills, '', {from: new Date(2026, 0, 6)}))).toEqual(['B-2', 'X-9']);
        expect(nums(filterBills(bills, '', {to: new Date(2026, 0, 5)}))).toEqual(['B-1', 'L-1']);
    });

    it('drops bills with unreadable dates only when a range is set', () => {
        expect(nums(filterBills(bills, '', {from: new Date(2000, 0, 1)}))).not.toContain('Q-1');
        expect(nums(filterBills(bills, ''))).toContain('Q-1');
    });

    it('combines search with the range', () => {
        expect(nums(filterBills(bills, 'acme', {from: new Date(2026, 0, 6)}))).toEqual(['B-2']);
    });
});
