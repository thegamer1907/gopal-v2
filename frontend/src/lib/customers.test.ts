import {describe, expect, it} from 'vitest';
import {db} from '../../wailsjs/go/models';
import {filterCustomers, NOTES_MAX, notesCounter, notesForSave} from '@/lib/customers';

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
        notes: '',
        ...extra,
    });

describe('filterCustomers', () => {
    const list = [
        cust(1, 'Agarwal General Store', {notes: 'Pays by CHEQUE every Monday'}),
        cust(2, 'Bansal Kirana Store', {city: 'Agra', mobile: '9000000002'}),
        cust(3, 'Dixit Super Mart', {nickName: 'Dixit', gstin: '00TEST0000A1Z9'}),
    ];

    it('returns everyone for a blank search', () => {
        expect(filterCustomers(list, '  ')).toEqual(list);
    });

    it('matches notes, case-insensitively (issue #12)', () => {
        expect(filterCustomers(list, 'cheque').map((c) => c.id)).toEqual([1]);
        expect(filterCustomers(list, ' monday ').map((c) => c.id)).toEqual([1]);
    });

    it('still matches name, nick name, city, mobile and GSTIN', () => {
        expect(filterCustomers(list, 'bansal').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, 'dixit').map((c) => c.id)).toEqual([3]);
        expect(filterCustomers(list, 'agra').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, '0000002').map((c) => c.id)).toEqual([2]);
        expect(filterCustomers(list, 'a1z9').map((c) => c.id)).toEqual([3]);
    });

    it('copes with a customer whose notes are missing', () => {
        const old = db.Customer.createFrom({...cust(4, 'Saini Stores'), notes: undefined});
        expect(filterCustomers([old], 'saini').map((c) => c.id)).toEqual([4]);
        expect(filterCustomers([old], 'cheque')).toEqual([]);
    });
});

describe('notes helpers', () => {
    it('caps notes at 500 characters', () => {
        expect(NOTES_MAX).toBe(500);
    });

    it('trims on save, keeps inner line breaks, and never exceeds the cap', () => {
        expect(notesForSave('  Pays Monday\nCall first  ')).toBe('Pays Monday\nCall first');
        expect(notesForSave('   ')).toBe('');
        expect(notesForSave('x'.repeat(NOTES_MAX + 20))).toHaveLength(NOTES_MAX);
    });

    it('shows how much of the cap is used', () => {
        expect(notesCounter('')).toBe('0/500');
        expect(notesCounter('hello')).toBe('5/500');
    });
});
