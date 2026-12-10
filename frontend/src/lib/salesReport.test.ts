import {describe, expect, it} from 'vitest';
import {deliveryNumbers, selectionErrors, emptySelection} from '@/lib/deliveredOrders';
import {
    deliveryNoRangeLabel,
    emptySalesReportFilter,
    filterSalesReportOrders,
    inDeliveryNoRange,
    salesReportErrors,
    salesReportFilename,
    salesReportValid,
    type SalesReportFilter,
} from '@/lib/salesReport';

// Delivered orders #90–#96 on consecutive October days, plus two pending orders (no Delivery #).
const orders = [
    {id: 1, date: '01-Oct-26', delivered: true, deliveryNo: 90},
    {id: 2, date: '02-Oct-26', delivered: true, deliveryNo: 91},
    {id: 3, date: '03-Oct-26', delivered: true, deliveryNo: 92},
    {id: 4, date: '04-Oct-26', delivered: true, deliveryNo: 93},
    {id: 5, date: '05-Oct-26', delivered: true, deliveryNo: 94},
    {id: 6, date: '06-Oct-26', delivered: true, deliveryNo: 95},
    {id: 7, date: '07-Oct-26', delivered: true, deliveryNo: 96},
    {id: 8, date: '03-Oct-26', delivered: false, deliveryNo: 0},
    {id: 9, date: '08-Oct-26', delivered: false, deliveryNo: 0},
];
const options = deliveryNumbers(orders);
const f = (over: Partial<SalesReportFilter>): SalesReportFilter => ({...emptySalesReportFilter, ...over});
const ids = (xs: {id: number}[]) => xs.map((o) => o.id);

describe('Sales Report Delivery # range', () => {
    it('no range keeps every order (pending too)', () => {
        expect(ids(filterSalesReportOrders(orders, emptySalesReportFilter, options))).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9]);
    });

    it('From and To are inclusive', () => {
        expect(ids(filterSalesReportOrders(orders, f({from: '91', to: '93'}), options))).toEqual([2, 3, 4]);
    });

    it('blank From / To is open-ended, and pending orders never match a range', () => {
        expect(ids(filterSalesReportOrders(orders, f({to: '91'}), options))).toEqual([1, 2]);
        expect(ids(filterSalesReportOrders(orders, f({from: '95'}), options))).toEqual([6, 7]);
        expect(inDeliveryNoRange({delivered: false, deliveryNo: 0}, '', '95')).toBe(false);
    });

    it('works together with the date range and delivery status', () => {
        const range = {from: new Date(2026, 9, 3), to: new Date(2026, 9, 8)};
        expect(ids(filterSalesReportOrders(orders, f({range}), options))).toEqual([3, 4, 5, 6, 7, 8, 9]);
        expect(ids(filterSalesReportOrders(orders, f({range, from: '90', to: '94'}), options))).toEqual([3, 4, 5]);
        expect(ids(filterSalesReportOrders(orders, f({status: 'pending', from: '90'}), options))).toEqual([]);
        expect(ids(filterSalesReportOrders(orders, f({status: 'pending'}), options))).toEqual([8, 9]);
        expect(ids(filterSalesReportOrders(orders, f({status: 'delivered', to: '90'}), options))).toEqual([1]);
    });

    it('an unknown number is an error and selects nothing', () => {
        const bad = f({from: '90', to: '120'});
        expect(salesReportErrors(bad, options)).toEqual({from: '', to: 'No such delivery number'});
        expect(salesReportValid(bad, options)).toBe(false);
        expect(filterSalesReportOrders(orders, bad, options)).toEqual([]);
        expect(salesReportErrors(f({from: 'abc'}), options).from).toBe('No such delivery number');
    });

    it('From after To is an error', () => {
        const bad = f({from: '95', to: '90'});
        expect(salesReportErrors(bad, options)).toEqual({from: '', to: 'End is before start'});
        expect(filterSalesReportOrders(orders, bad, options)).toEqual([]);
    });

    it('the Delivered Orders selector keeps its validation', () => {
        expect(selectionErrors({...emptySelection, mode: 'number', from: '99', to: ''}, options).from).toBe('No such delivery number');
        expect(selectionErrors({...emptySelection, mode: 'date', from: '99', to: ''}, options)).toEqual({from: '', to: ''});
    });
});

describe('Sales Report labels', () => {
    it('Delivery # range label', () => {
        expect(deliveryNoRangeLabel(f({}))).toBe('');
        expect(deliveryNoRangeLabel(f({from: '90', to: '95'}))).toBe('#90 to #95');
        expect(deliveryNoRangeLabel(f({from: '90'}))).toBe('#90 onwards');
        expect(deliveryNoRangeLabel(f({to: '95'}))).toBe('up to #95');
    });

    it('filename', () => {
        expect(salesReportFilename(f({}))).toBe('Sales Report (All).xlsx');
        expect(salesReportFilename(f({status: 'pending'}))).toBe('Sales Report - Pending (All).xlsx');
        const range = {from: new Date(2026, 9, 1), to: new Date(2026, 9, 29)};
        expect(salesReportFilename(f({range}))).toBe('Sales Report (01-Oct-26 to 29-Oct-26).xlsx');
        expect(salesReportFilename(f({status: 'delivered', from: '90', to: '95', range}))).toBe(
            'Sales Report - Delivered (#90 to #95, 01-Oct-26 to 29-Oct-26).xlsx',
        );
    });
});
