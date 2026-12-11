import {describe, expect, it} from 'vitest';
import {db} from '../../wailsjs/go/models';
import {filterCustomers} from '@/lib/customers';

const cust = (id: number, name: string, extra: Partial<db.Customer> = {}) =>
    db.Customer.createFrom({
        id,
        name,
        nickName: '',
        address1: '',
        address2: '',
        city: 'Meerut',
        state: '',
        pincode: '',
        gstin: '',
        mobile: '',
        ...extra,
    });

describe('filterCustomers', () => {
    const list = [
        cust(1, 'Agarwal General Store'),
        cust(2, 'Bansal Kirana Store', {city: 'Agra', mobile: '9000000002'}),
        cust(3, 'Dixit Super Mart', {nickName: 'Dixit', gstin: '00TEST0000A1Z9'}),
    ];

    it('returns everyone for a blank search', () => {
        expect(filterCustomers(list, '  ')).toEqual(list);
    });

    it('matches name, nick name, city, mobile and GSTIN, case-insensitively', () => {
        expect(filterCustomers(list, 'bansal').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, 'DIXIT').map((c) => c.id)).toEqual([3]);
        expect(filterCustomers(list, ' agra ').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, '0000002').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, 'a1z9').map((c) => c.id)).toEqual([3]);
    });

    // Issue #14 reverted Notes: even a stale object still carrying a notes field (e.g. from
    // an old build) must not be found by its notes text.
    it('does not match notes text (issue #14)', () => {
        const stale = db.Customer.createFrom({...cust(4, 'Saini Stores'), notes: 'Pays by cheque every Monday'});
        expect(filterCustomers([stale], 'cheque')).toEqual([]);
        expect(filterCustomers([stale], 'saini').map((c) => c.id)).toEqual([4]);
    });

    it('db.Customer has no notes field any more (issue #14)', () => {
        expect('notes' in cust(5, 'Tiwari Traders')).toBe(false);
    });
});
