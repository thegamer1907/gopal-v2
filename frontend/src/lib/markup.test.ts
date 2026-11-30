import {describe, expect, it} from 'vitest';
import {db} from '../../wailsjs/go/models';
import {
    applyMarkup, effectiveMarkup, finalRateByItem, isBelowFinalRate, lineFinalRate, markupFromInput, markupToInput,
} from './markup';

describe('isBelowFinalRate', () => {
    it('rate lower than final rate → true', () => expect(isBelowFinalRate('19.5', 20)).toBe(true));
    it('equal or higher → false', () => {
        expect(isBelowFinalRate('20', 20)).toBe(false);
        expect(isBelowFinalRate('25', 20)).toBe(false);
    });
    it('no final rate → false', () => {
        expect(isBelowFinalRate('5', null)).toBe(false);
        expect(isBelowFinalRate('5', undefined)).toBe(false);
    });
    it('empty or invalid rate → false', () => {
        expect(isBelowFinalRate('', 20)).toBe(false);
        expect(isBelowFinalRate('  ', 20)).toBe(false);
        expect(isBelowFinalRate('abc', 20)).toBe(false);
    });
    it('rate 0 is below a positive final rate', () => expect(isBelowFinalRate('0', 20)).toBe(true));
    it('compares at the 2 decimals shown', () => {
        expect(isBelowFinalRate('20.4', 20.4000001)).toBe(false);
        expect(isBelowFinalRate('20.39', 20.4)).toBe(true);
    });
});

describe('lineFinalRate', () => {
    const rates = new Map([[1, 20]]);
    it('applies the effective markup', () =>
        expect(lineFinalRate({id: 1, markupPercent: null, companyMarkupPercent: 2}, rates)).toBeCloseTo(20.4));
    it('null with no item or no purchase', () => {
        expect(lineFinalRate(null, rates)).toBeNull();
        expect(lineFinalRate({id: 2}, rates)).toBeNull();
    });
});

describe('effectiveMarkup', () => {
    it('item overrides company', () => expect(effectiveMarkup({markupPercent: 2.5, companyMarkupPercent: 3})).toBe(2.5));
    it('item 0 cancels company', () => expect(effectiveMarkup({markupPercent: 0, companyMarkupPercent: 3})).toBe(0));
    it('falls back to company', () => expect(effectiveMarkup({markupPercent: null, companyMarkupPercent: 3})).toBe(3));
    it('neither → 0', () => expect(effectiveMarkup({markupPercent: null, companyMarkupPercent: null})).toBe(0));
});

describe('applyMarkup', () => {
    it('20 + 2% = 20.4', () => expect(applyMarkup(20, 2)).toBeCloseTo(20.4));
    it('0% leaves the rate', () => expect(applyMarkup(20, 0)).toBe(20));
});

describe('markup form conversion', () => {
    it('blank → null, 0 → 0', () => {
        expect(markupFromInput('  ')).toBeNull();
        expect(markupFromInput('0')).toBe(0);
        expect(markupFromInput('2.5')).toBe(2.5);
    });
    it('null → blank', () => {
        expect(markupToInput(null)).toBe('');
        expect(markupToInput(0)).toBe('0');
    });
});

describe('finalRateByItem', () => {
    const line = (itemId: number, taxValue: number) =>
        db.PurchaseBillItem.createFrom({itemId, taxQty: 10, taxValue, dQty: 0, dValue: 0, gstPercent: 0, itemPackSize: 1});
    it('uses the latest bill (date, then id) and omits items with no bill', () => {
        const bills = [
            db.PurchaseBill.createFrom({id: 1, date: '01-Jan-26', items: [line(1, 100)]}),
            db.PurchaseBill.createFrom({id: 2, date: '05-Feb-26', items: [line(1, 200)]}),
            db.PurchaseBill.createFrom({id: 3, date: '01-Jan-26', items: [line(1, 999)]}),
        ];
        const m = finalRateByItem(bills);
        expect(m.get(1)).toBeCloseTo(20); // 200 / 10 / 1
        expect(m.has(2)).toBe(false);
    });
});
