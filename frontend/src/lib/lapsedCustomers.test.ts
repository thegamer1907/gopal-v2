import {describe, expect, it} from 'vitest';
import {db} from '../../wailsjs/go/models';
import {
    isReminderDue,
    lapsedCustomers,
    reminderDaysFromInput,
    reminderDaysToInput,
    reminderDaysValid,
    snoozeEnd,
} from '@/lib/lapsedCustomers';

const order = (id: number, customerId: number, date: string) =>
    db.SalesOrder.createFrom({
        id,
        customerId,
        customerName: `Cust ${customerId}`,
        customerNickName: '',
        customerCity: 'Meerut',
        date,
        items: [db.SalesOrderItem.createFrom({itemId: 1, itemPackSize: 10, rate: 2, qty: 3, customPackSize: 0})],
    });

const snooze = (customerId: number, snoozedOn: string, amount: number, unit: string) =>
    db.CustomerSnooze.createFrom({customerId, snoozedOn, amount, unit});

const ymd = (d: Date | undefined) => d && [d.getFullYear(), d.getMonth() + 1, d.getDate()];

describe('snoozeEnd', () => {
    it('adds days, weeks and calendar months', () => {
        expect(ymd(snoozeEnd({snoozedOn: '29-Oct-26', amount: 15, unit: 'day'}))).toEqual([2026, 11, 13]);
        expect(ymd(snoozeEnd({snoozedOn: '29-Oct-26', amount: 2, unit: 'week'}))).toEqual([2026, 11, 12]);
        expect(ymd(snoozeEnd({snoozedOn: '29-Oct-26', amount: 2, unit: 'month'}))).toEqual([2026, 12, 29]);
    });

    it('clamps months to the end of a shorter month and rolls the year', () => {
        expect(ymd(snoozeEnd({snoozedOn: '31-Jan-26', amount: 1, unit: 'month'}))).toEqual([2026, 2, 28]);
        expect(ymd(snoozeEnd({snoozedOn: '31-Jan-28', amount: 1, unit: 'month'}))).toEqual([2028, 2, 29]);
        expect(ymd(snoozeEnd({snoozedOn: '15-Nov-26', amount: 3, unit: 'month'}))).toEqual([2027, 2, 15]);
    });

    it('is undefined for an unparseable stored date', () => {
        expect(snoozeEnd({snoozedOn: 'nonsense', amount: 1, unit: 'day'})).toBeUndefined();
    });
});

describe('lapsedCustomers with snoozes', () => {
    const today = new Date(2026, 9, 29); // 29-Oct-26
    const orders = [order(1, 1, '01-Sep-26'), order(2, 2, '10-Sep-26'), order(3, 3, '20-Sep-26')];

    it('lists oldest-first with no snoozes', () => {
        expect(lapsedCustomers(orders, today).map((c) => c.customerId)).toEqual([1, 2, 3]);
    });

    it('hides a customer while snoozed and shows them again on the end date', () => {
        const s = [snooze(1, '29-Oct-26', 15, 'day')]; // ends 13-Nov-26
        expect(lapsedCustomers(orders, today, 10, s).map((c) => c.customerId)).toEqual([2, 3]);
        expect(lapsedCustomers(orders, new Date(2026, 10, 12), 10, s).map((c) => c.customerId)).toEqual([2, 3]);
        expect(lapsedCustomers(orders, new Date(2026, 10, 13), 10, s).map((c) => c.customerId)).toEqual([1, 2, 3]);
    });

    it('ignores an expired or unparseable snooze', () => {
        const s = [snooze(1, '01-Oct-26', 15, 'day'), snooze(2, 'garbage', 5, 'day')];
        expect(lapsedCustomers(orders, today, 10, s).map((c) => c.customerId)).toEqual([1, 2, 3]);
    });

    it('drops snoozed customers before the limit so the next one fills the slot', () => {
        const s = [snooze(1, '29-Oct-26', 1, 'month')];
        expect(lapsedCustomers(orders, today, 2, s).map((c) => c.customerId)).toEqual([2, 3]);
    });

    it('returns nothing when everyone is snoozed', () => {
        const s = [1, 2, 3].map((id) => snooze(id, '29-Oct-26', 1, 'week'));
        expect(lapsedCustomers(orders, today, 10, s)).toEqual([]);
    });
});

describe('Reminder days form field', () => {
    it('accepts blank or a whole number of at least 1', () => {
        for (const ok of ['', '  ', '1', '7', '15', '365']) expect(reminderDaysValid(ok)).toBe(true);
        for (const bad of ['0', '00', '1.5', '-3', 'abc', '7.']) expect(reminderDaysValid(bad)).toBe(false);
    });

    it('turns blank into null (standard rule) and a number into that number', () => {
        expect(reminderDaysFromInput('')).toBeNull();
        expect(reminderDaysFromInput(' 7 ')).toBe(7);
        expect(reminderDaysFromInput('0')).toBeNull();
        expect(reminderDaysToInput(undefined)).toBe('');
        expect(reminderDaysToInput(null)).toBe('');
        expect(reminderDaysToInput(30)).toBe('30');
    });
});

describe('lapsedCustomers with per-customer Reminder days', () => {
    const cust = (id: number, reminderDays?: number) => db.Customer.createFrom({id, reminderDays});

    it('is due once N days have passed: last order 1-Dec, N = 7 → shows from 8-Dec', () => {
        expect(isReminderDue(6, 7)).toBe(false);
        expect(isReminderDue(7, 7)).toBe(true);
        expect(isReminderDue(0, undefined)).toBe(true);
        expect(isReminderDue(0, null)).toBe(true);

        const orders = [order(1, 1, '01-Dec-26')];
        const customers = [cust(1, 7)];
        expect(lapsedCustomers(orders, new Date(2026, 11, 7), 10, [], customers)).toEqual([]);
        const shown = lapsedCustomers(orders, new Date(2026, 11, 8), 10, [], customers);
        expect(shown.map((c) => [c.customerId, c.daysAgo])).toEqual([[1, 7]]);
    });

    it('keeps the standard rule for customers with blank Reminder days', () => {
        const orders = [order(1, 1, '01-Dec-26'), order(2, 2, '09-Dec-26')];
        const today = new Date(2026, 11, 10);
        const withBlank = lapsedCustomers(orders, today, 10, [], [cust(1), cust(2)]);
        expect(withBlank).toEqual(lapsedCustomers(orders, today));
        expect(withBlank.map((c) => c.customerId)).toEqual([1, 2]);
    });

    it('mixes both: a custom customer not yet due is hidden, the rest stay', () => {
        const orders = [order(1, 1, '01-Sep-26'), order(2, 2, '10-Sep-26'), order(3, 3, '20-Oct-26')];
        const today = new Date(2026, 9, 29); // 29-Oct-26: customer 3 ordered 9 days ago
        expect(lapsedCustomers(orders, today, 10, [], [cust(3, 15)]).map((c) => c.customerId)).toEqual([1, 2]);
        expect(lapsedCustomers(orders, today, 10, [], [cust(3, 9)]).map((c) => c.customerId)).toEqual([1, 2, 3]);
    });

    it('always shows a due custom customer, even past the standard limit', () => {
        const orders = [order(1, 1, '01-Sep-26'), order(2, 2, '10-Sep-26'), order(3, 3, '20-Oct-26')];
        const today = new Date(2026, 9, 29);
        // Limit 1: one standard customer (the most lapsed), plus customer 3, who is due.
        expect(lapsedCustomers(orders, today, 1, [], [cust(3, 5)]).map((c) => c.customerId)).toEqual([1, 3]);
    });

    it("still honours Don't remind me for a customer with Reminder days", () => {
        const orders = [order(1, 1, '01-Sep-26'), order(2, 2, '10-Sep-26')];
        const today = new Date(2026, 9, 29);
        const s = [snooze(1, '29-Oct-26', 1, 'week')];
        expect(lapsedCustomers(orders, today, 10, s, [cust(1, 7)]).map((c) => c.customerId)).toEqual([2]);
        // The snooze ends 05-Nov-26; customer 1 is long past their 7 days, so they're back.
        expect(lapsedCustomers(orders, new Date(2026, 10, 5), 10, s, [cust(1, 7)]).map((c) => c.customerId)).toEqual([1, 2]);
    });
});
