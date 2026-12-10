import {useEffect, useMemo, useState} from 'react';
import type {ReactNode} from 'react';
import {FileSpreadsheet, Package, ClipboardList, Calendar as CalendarIcon, Printer, Archive, ChevronRight, Eye} from 'lucide-react';
import type {DateRange} from 'react-day-picker';
import {
    ListPurchaseBills,
    ExportPurchaseSummary,
    ListItems,
    ListSalesOrders,
    ExportStockReport,
    ExportOrderReport,
    ExportDeliveredOrdersPDF,
    ExportDeliveredOrdersExcelZip,
} from '../../wailsjs/go/main/App';
import {db, reports} from '../../wailsjs/go/models';
import {Button, buttonVariants} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {Calendar} from '@/components/ui/calendar';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {DateRangeFilter} from '@/components/DateRangeFilter';
import {DeliveredOrderSelector} from '@/components/DeliveredOrderSelector';
import {DeliveryNoCombobox} from '@/components/DeliveryNoCombobox';
import {DeliveredOrdersPdfPreview} from '@/components/DeliveredOrdersPdfPreview';
import {ReportTable} from '@/components/ReportTable';
import {ReportView} from '@/components/ReportView';
import {
    deliveryNumbers,
    emptySelection,
    inDateRange,
    selectDeliveredOrders,
    selectionLabel,
    selectionValid,
    type DeliveredSelection,
} from '@/lib/deliveredOrders';
import {parseDate, formatDate, displayDate, todayDate} from '@/lib/date';
import {calcLine, fmt} from '@/lib/purchaseBill';
import {computeStockRows} from '@/lib/stockReport';
import {orderReportColumns, purchaseSummaryColumns, stockReportColumns} from '@/lib/reportColumns';
import {calcOrderLine, effectivePackSize, orderExportFilename, toOrderExportData} from '@/lib/salesOrder';
import {
    deliveryFilterLabel,
    deliveryNoRangeLabel,
    emptySalesReportFilter,
    filterSalesReportOrders,
    salesReportErrors,
    salesReportFilename,
    salesReportValid,
    type DeliveryFilter,
    type SalesReportFilter,
} from '@/lib/salesReport';
import {cn} from '@/lib/utils';

// Reports (/reports) — a list of downloadable reports, one row per report; clicking a row
// expands its options inline (one open at a time). A future report is just another
// ReportRow. See docs/UI.md.
//
// Report math is never re-derived here: every row is built from the same calcLine/
// calcOrderLine formulas the Add/View Bill and Add/View Order screens use, then handed
// to the Go side purely to lay out and save as an .xlsx file. Date filtering (a range,
// or a Stock Report "as of" cutoff) always happens here in the frontend too, via
// @/lib/date's parseDate — purchase_bills.date/sales_orders.date are free-text strings,
// never safely comparable in SQL (see docs/DECISIONS.md).

const inRange = inDateRange;

function toRows(bills: db.PurchaseBill[]): reports.PurchaseSummaryRow[] {
    const rows: reports.PurchaseSummaryRow[] = [];
    for (const bill of bills) {
        for (const it of bill.items) {
            const calc = calcLine({
                taxQty: it.taxQty,
                taxValue: it.taxValue,
                dQty: it.dQty,
                dValue: it.dValue,
                gstPercent: it.gstPercent,
                packSize: it.itemPackSize,
            });
            rows.push(
                reports.PurchaseSummaryRow.createFrom({
                    date: displayDate(bill.date),
                    companyName: bill.companyName,
                    billNumber: bill.billNumber,
                    itemName: it.itemName,
                    hsn: it.hsn,
                    packSize: it.itemPackSize,
                    taxQty: it.taxQty,
                    taxValue: it.taxValue,
                    dQty: it.dQty,
                    dValue: it.dValue,
                    gstPercent: it.gstPercent,
                    gstAmount: calc.gstAmount,
                    taxBillAmount: calc.taxBillAmount,
                    billValue: calc.billValue,
                    billingRate: calc.billingRate,
                    finalRate: calc.finalRate,
                    discount: it.discount,
                    remarks: it.remarks,
                }),
            );
        }
    }
    // Chronological register: oldest first, ties broken by bill number.
    rows.sort((a, b) => {
        const da = parseDate(a.date) ?? new Date(0);
        const dbDate = parseDate(b.date) ?? new Date(0);
        if (da.getTime() !== dbDate.getTime()) return da.getTime() - dbDate.getTime();
        return a.billNumber.localeCompare(b.billNumber);
    });
    return rows;
}

// "01-Oct-26 to 29-Oct-26" for a picked range, "All dates" when none.
function rangeLabel(range: DateRange | undefined): string {
    if (!range?.from) return 'All dates';
    return `${formatDate(range.from)} to ${formatDate(range.to ?? range.from)}`;
}

function filenameFor(range: DateRange | undefined): string {
    if (range?.from) {
        const from = formatDate(range.from);
        const to = range.to ? formatDate(range.to) : from;
        return `Purchase Summary (${from} to ${to}).xlsx`;
    }
    return 'Purchase Summary (All).xlsx';
}

// --- Stock Report --- (row math lives in @/lib/stockReport)

function stockFilenameFor(asOfDate: string): string {
    return `Stock Report (as of ${asOfDate}).xlsx`;
}

// --- Sales Report (the Order Report's UI name; identifiers keep the "order" naming) ---
// Filtering (date range, delivery status, Delivery # range) and the filename live in
// @/lib/salesReport.

function toOrderReportRows(orders: db.SalesOrder[], items: db.Item[]): reports.OrderReportRow[] {
    // An order line only knows its item; the company comes from the item master.
    const companyByItem = new Map(items.map((i) => [i.id, i.companyName]));
    // Sort orders (not the flattened rows) so each order's lines stay together — date
    // ascending, tie-broken by id since orders have no bill-number-style identifier.
    const sorted = [...orders].sort((a, b) => {
        const da = parseDate(a.date) ?? new Date(0);
        const db_ = parseDate(b.date) ?? new Date(0);
        if (da.getTime() !== db_.getTime()) return da.getTime() - db_.getTime();
        return a.id - b.id;
    });

    const rows: reports.OrderReportRow[] = [];
    for (const order of sorted) {
        for (const it of order.items) {
            const packSize = effectivePackSize({itemPackSize: it.itemPackSize, customPackSize: it.customPackSize});
            const {finalAmount} = calcOrderLine({rate: it.rate, qty: it.qty, packSize});
            rows.push(
                reports.OrderReportRow.createFrom({
                    date: displayDate(order.date),
                    customerName: order.customerName,
                    customerCity: order.customerCity,
                    companyName: companyByItem.get(it.itemId) ?? '',
                    itemName: it.itemName,
                    packSize,
                    gstPercent: it.gstPercent,
                    hsn: it.hsn,
                    qty: it.qty,
                    rate: it.rate,
                    finalAmount,
                    delivered: order.delivered,
                    deliveryNo: order.deliveryNo,
                }),
            );
        }
    }
    return rows;
}

// --- Print Delivered Orders ---

function deliveredOrdersFilenameFor(sel: DeliveredSelection): string {
    return `Delivered Orders (${selectionLabel(sel)}).pdf`;
}

function deliveredOrdersZipFilenameFor(sel: DeliveredSelection): string {
    return `Delivered Orders Excel (${selectionLabel(sel)}).zip`;
}

// One report line: a full-width button (icon, title, description, chevron) that reveals
// the report's options beneath it. Native <button>, not a Radix asChild trigger (React-18
// ref footgun — see CLAUDE.md).
function ReportRow({icon, title, description, open, onToggle, children}: {
    icon: ReactNode;
    title: string;
    description: string;
    open: boolean;
    onToggle: () => void;
    children: ReactNode;
}) {
    return (
        <div>
            <button
                type="button"
                aria-expanded={open}
                onClick={onToggle}
                className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/50 focus-visible:bg-muted/50 focus-visible:outline-none"
            >
                {icon}
                <span className="font-medium">{title}</span>
                <span className="hidden truncate text-sm text-muted-foreground sm:inline">{description}</span>
                <ChevronRight className={cn('ml-auto size-4 shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')}/>
            </button>
            {open && <div className="space-y-4 border-t bg-muted/30 px-4 py-4">{children}</div>}
        </div>
    );
}

export function Reports() {
    const [openId, setOpenId] = useState<string | null>(null);
    const toggle = (id: string) => setOpenId((cur) => (cur === id ? null : id));
    // On-screen view of one report (Reports → View). Keeping it as state means Back returns to
    // the list with every filter / as-of date / open row exactly as it was.
    const [view, setView] = useState<'purchase' | 'stock' | 'orders' | 'print' | null>(null);
    const [bills, setBills] = useState<db.PurchaseBill[]>([]);
    const [items, setItems] = useState<db.Item[]>([]);
    const [orders, setOrders] = useState<db.SalesOrder[]>([]);
    const [loading, setLoading] = useState(true);
    const [loadError, setLoadError] = useState('');

    useEffect(() => {
        Promise.all([ListPurchaseBills(), ListItems(), ListSalesOrders()])
            .then(([b, i, o]) => {
                setBills(b);
                setItems(i);
                setOrders(o);
            })
            .catch((e) => setLoadError(String(e)))
            .finally(() => setLoading(false));
    }, []);

    // --- Purchase Summary state ---
    const [range, setRange] = useState<DateRange | undefined>(undefined);
    const [busy, setBusy] = useState(false);
    const [saved, setSaved] = useState('');
    const [error, setError] = useState('');

    const filteredBills = useMemo(() => bills.filter((b) => inRange(b, range)), [bills, range]);
    const rows = useMemo(() => toRows(filteredBills), [filteredBills]);
    const totalValue = useMemo(() => rows.reduce((sum, r) => sum + r.billValue, 0), [rows]);

    async function download() {
        setSaved('');
        setError('');
        setBusy(true);
        try {
            const path = await ExportPurchaseSummary(rows, filenameFor(range));
            if (path) setSaved(`Saved to ${path}`);
        } catch (e: any) {
            setError(String(e));
        } finally {
            setBusy(false);
        }
    }

    // --- Stock Report state ---
    const [asOfDate, setAsOfDate] = useState(todayDate());
    const [asOfOpen, setAsOfOpen] = useState(false);
    const [stockBusy, setStockBusy] = useState(false);
    const [stockSaved, setStockSaved] = useState('');
    const [stockError, setStockError] = useState('');

    const parsedAsOf = useMemo(() => parseDate(asOfDate), [asOfDate]);
    const stockRows = useMemo(
        () => computeStockRows(items, bills, orders, parsedAsOf),
        [items, bills, orders, parsedAsOf],
    );

    async function downloadStock() {
        setStockSaved('');
        setStockError('');
        setStockBusy(true);
        try {
            const path = await ExportStockReport(stockRows, asOfDate, stockFilenameFor(asOfDate));
            if (path) setStockSaved(`Saved to ${path}`);
        } catch (e: any) {
            setStockError(String(e));
        } finally {
            setStockBusy(false);
        }
    }

    // --- Sales Report state ---
    const [orderFilter, setOrderFilter] = useState<SalesReportFilter>(emptySalesReportFilter);
    const [orderBusy, setOrderBusy] = useState(false);
    const [orderSaved, setOrderSaved] = useState('');
    const [orderError, setOrderError] = useState('');

    // Delivery # options = every existing delivery number (same list as the Delivered Orders cards).
    const deliveryNos = useMemo(() => deliveryNumbers(orders), [orders]);
    const orderErrors = salesReportErrors(orderFilter, deliveryNos);
    const orderValid = salesReportValid(orderFilter, deliveryNos);
    const filteredOrders = useMemo(
        () => filterSalesReportOrders(orders, orderFilter, deliveryNos),
        [orders, orderFilter, deliveryNos],
    );
    const orderRows = useMemo(() => toOrderReportRows(filteredOrders, items), [filteredOrders, items]);
    const orderTotalValue = useMemo(() => orderRows.reduce((sum, r) => sum + r.finalAmount, 0), [orderRows]);

    async function downloadOrderReport() {
        setOrderSaved('');
        setOrderError('');
        setOrderBusy(true);
        try {
            const path = await ExportOrderReport(orderRows, salesReportFilename(orderFilter));
            if (path) setOrderSaved(`Saved to ${path}`);
        } catch (e: any) {
            setOrderError(String(e));
        } finally {
            setOrderBusy(false);
        }
    }

    // --- Print Delivered Orders state ---
    const [printSel, setPrintSel] = useState<DeliveredSelection>(emptySelection);
    const [printBusy, setPrintBusy] = useState(false);
    const [printSaved, setPrintSaved] = useState('');
    const [printError, setPrintError] = useState('');

    const printValid = selectionValid(printSel, deliveryNos);
    const deliveredOrders = useMemo(
        () => selectDeliveredOrders(orders, printSel, deliveryNos),
        [orders, printSel, deliveryNos],
    );
    const printEntries = useMemo(
        () =>
            deliveredOrders.map((o) => {
                const {header, rows, deductions} = toOrderExportData(o);
                return reports.DeliveredOrdersPrintEntry.createFrom({deliveryNo: o.deliveryNo, header, rows, deductions});
            }),
        [deliveredOrders],
    );

    async function downloadDeliveredOrders() {
        setPrintSaved('');
        setPrintError('');
        setPrintBusy(true);
        try {
            const path = await ExportDeliveredOrdersPDF(printEntries, deliveredOrdersFilenameFor(printSel));
            if (path) setPrintSaved(`Saved to ${path}`);
        } catch (e: any) {
            setPrintError(String(e));
        } finally {
            setPrintBusy(false);
        }
    }

    // --- Export Delivered Orders (Excel zip) state ---
    const [zipSel, setZipSel] = useState<DeliveredSelection>(emptySelection);
    const [zipBusy, setZipBusy] = useState(false);
    const [zipSaved, setZipSaved] = useState('');
    const [zipError, setZipError] = useState('');

    const zipValid = selectionValid(zipSel, deliveryNos);
    const zipOrders = useMemo(
        () => selectDeliveredOrders(orders, zipSel, deliveryNos),
        [orders, zipSel, deliveryNos],
    );

    async function downloadDeliveredZip() {
        setZipSaved('');
        setZipError('');
        setZipBusy(true);
        try {
            const entries = zipOrders.map((o) => {
                const {header, rows, deductions} = toOrderExportData(o);
                return reports.DeliveredOrderExcelEntry.createFrom({
                    filename: orderExportFilename(o, 'xlsx'),
                    header,
                    rows,
                    deductions,
                });
            });
            const path = await ExportDeliveredOrdersExcelZip(entries, deliveredOrdersZipFilenameFor(zipSel));
            if (path) setZipSaved(`Saved to ${path}`);
        } catch (e: any) {
            setZipError(String(e));
        } finally {
            setZipBusy(false);
        }
    }

    // The green "Saved to …" (and red error) lines belong to the moment of the download: clear
    // them on the next click or keypress anywhere — Back, a filter, another row, anything. A new
    // download sets its own message after the save finishes, so it isn't wiped by its own click.
    useEffect(() => {
        const clearNotices = () => {
            setSaved('');
            setError('');
            setStockSaved('');
            setStockError('');
            setOrderSaved('');
            setOrderError('');
            setPrintSaved('');
            setPrintError('');
            setZipSaved('');
            setZipError('');
        };
        document.addEventListener('pointerdown', clearNotices, true);
        document.addEventListener('keydown', clearNotices, true);
        return () => {
            document.removeEventListener('pointerdown', clearNotices, true);
            document.removeEventListener('keydown', clearNotices, true);
        };
    }, []);

    // On-screen views: same rows/totals as the Excel/PDF downloads (see @/lib/reportColumns).
    if (view === 'purchase') {
        return (
            <ReportView
                title="Purchase Summary"
                summary={`${rangeLabel(range)} · ${rows.length} line${rows.length === 1 ? '' : 's'} across ${filteredBills.length} bill${filteredBills.length === 1 ? '' : 's'}`}
                onBack={() => setView(null)}
                downloadLabel="Download Excel"
                onDownload={download}
                downloading={busy}
                notice={saved}
                error={error}
            >
                <ReportTable columns={purchaseSummaryColumns} rows={rows}/>
            </ReportView>
        );
    }
    if (view === 'stock') {
        return (
            <ReportView
                title={`Stock Report — as of ${asOfDate}`}
                summary={`${stockRows.length} item${stockRows.length === 1 ? '' : 's'}`}
                onBack={() => setView(null)}
                downloadLabel="Download Excel"
                onDownload={downloadStock}
                downloading={stockBusy}
                notice={stockSaved}
                error={stockError}
            >
                <ReportTable columns={stockReportColumns} rows={stockRows}/>
            </ReportView>
        );
    }
    if (view === 'orders') {
        return (
            <ReportView
                title="Sales Report"
                summary={`${deliveryFilterLabel[orderFilter.status]} · ${deliveryNoRangeLabel(orderFilter) ? `Delivery ${deliveryNoRangeLabel(orderFilter)} · ` : ''}${rangeLabel(orderFilter.range)} ·${orderRows.length} line${orderRows.length === 1 ? '' : 's'} across ${filteredOrders.length} order${filteredOrders.length === 1 ? '' : 's'}`}
                onBack={() => setView(null)}
                downloadLabel="Download Excel"
                onDownload={downloadOrderReport}
                downloading={orderBusy}
                notice={orderSaved}
                error={orderError}
            >
                <ReportTable columns={orderReportColumns} rows={orderRows}/>
            </ReportView>
        );
    }
    if (view === 'print') {
        return (
            <ReportView
                title="Delivered Orders"
                summary={`${selectionLabel(printSel)} · ${deliveredOrders.length} order${deliveredOrders.length === 1 ? '' : 's'}`}
                onBack={() => setView(null)}
                downloadLabel="Download PDF"
                onDownload={downloadDeliveredOrders}
                downloading={printBusy}
                notice={printSaved}
                error={printError}
            >
                <DeliveredOrdersPdfPreview entries={printEntries}/>
            </ReportView>
        );
    }

    return (
        <div className="space-y-4">

            {loadError && <p className="text-sm text-destructive">{loadError}</p>}

            <div className="divide-y overflow-hidden rounded-lg border">
                <ReportRow
                    icon={<FileSpreadsheet className="size-5 text-muted-foreground"/>}
                    title="Purchase Summary"
                    description="Every purchase bill line, with GST and totals."
                    open={openId === 'purchase'}
                    onToggle={() => toggle('purchase')}
                >
                    <DateRangeFilter value={range} onChange={setRange}/>

                    <p className="text-sm text-muted-foreground">
                        {loading
                            ? 'Loading…'
                            : rows.length === 0
                              ? 'No purchase bills in this range.'
                              : `${rows.length} line${rows.length === 1 ? '' : 's'} across ${filteredBills.length} bill${filteredBills.length === 1 ? '' : 's'} · ${fmt(totalValue)}`}
                    </p>

                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setView('purchase')} disabled={loading || rows.length === 0}>
                            <Eye className="size-4"/>
                            View
                        </Button>
                        <Button onClick={download} disabled={busy || loading || rows.length === 0}>
                            {busy ? 'Preparing…' : 'Download Excel'}
                        </Button>
                    </div>

                    {saved && <p className="text-sm text-emerald-600">{saved}</p>}
                    {error && <p className="text-sm text-destructive">{error}</p>}
                </ReportRow>

                <ReportRow
                    icon={<Package className="size-5 text-muted-foreground"/>}
                    title="Stock Report"
                    description="Every item's stock as of a chosen date."
                    open={openId === 'stock'}
                    onToggle={() => toggle('stock')}
                >
                    <div className="relative w-[180px]">
                        <Input
                            aria-label="As of date"
                            placeholder="dd-mmm-yy"
                            autoComplete="off"
                            className="pr-9"
                            value={asOfDate}
                            onChange={(e) => setAsOfDate(e.target.value)}
                        />
                        <Popover open={asOfOpen} onOpenChange={setAsOfOpen}>
                            <PopoverTrigger
                                type="button"
                                aria-label="Pick a date"
                                className={cn(
                                    buttonVariants({variant: 'ghost', size: 'icon'}),
                                    'absolute right-1 top-1 size-7 text-muted-foreground',
                                )}
                            >
                                <CalendarIcon className="size-4"/>
                            </PopoverTrigger>
                            <PopoverContent className="w-auto p-0" align="end">
                                <Calendar
                                    mode="single"
                                    selected={parsedAsOf}
                                    defaultMonth={parsedAsOf}
                                    onSelect={(d) => {
                                        if (d) {
                                            setAsOfDate(formatDate(d));
                                            setAsOfOpen(false);
                                        }
                                    }}
                                />
                            </PopoverContent>
                        </Popover>
                    </div>

                    <p className="text-sm text-muted-foreground">
                        {loading
                            ? 'Loading…'
                            : !parsedAsOf
                              ? 'Enter a valid date.'
                              : `${stockRows.length} item${stockRows.length === 1 ? '' : 's'} · stock as of ${asOfDate}`}
                    </p>

                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setView('stock')} disabled={loading || !parsedAsOf || stockRows.length === 0}>
                            <Eye className="size-4"/>
                            View
                        </Button>
                        <Button onClick={downloadStock} disabled={stockBusy || loading || !parsedAsOf || stockRows.length === 0}>
                            {stockBusy ? 'Preparing…' : 'Download Excel'}
                        </Button>
                    </div>

                    {stockSaved && <p className="text-sm text-emerald-600">{stockSaved}</p>}
                    {stockError && <p className="text-sm text-destructive">{stockError}</p>}
                </ReportRow>

                <ReportRow
                    icon={<ClipboardList className="size-5 text-muted-foreground"/>}
                    title="Sales Report"
                    description="Every sales line, filterable by delivery status and Delivery #."
                    open={openId === 'orders'}
                    onToggle={() => toggle('orders')}
                >
                    <div className="flex flex-wrap items-center gap-2">
                        <Select value={orderFilter.status} onValueChange={(v) => setOrderFilter((f) => ({...f, status: v as DeliveryFilter}))}>
                            <SelectTrigger size="sm" className="w-[150px]">
                                <SelectValue/>
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="all">All orders</SelectItem>
                                <SelectItem value="delivered">Delivered only</SelectItem>
                                <SelectItem value="pending">Pending only</SelectItem>
                            </SelectContent>
                        </Select>
                        <DateRangeFilter value={orderFilter.range} onChange={(range) => setOrderFilter((f) => ({...f, range}))}/>
                    </div>

                    <div className="flex flex-wrap items-start gap-2" data-testid="sales-report-delivery-range">
                        <span className="pt-2 text-sm text-muted-foreground">Delivery #</span>
                        <DeliveryNoCombobox
                            options={deliveryNos}
                            value={orderFilter.from}
                            onChange={(from) => setOrderFilter((f) => ({...f, from}))}
                            placeholder="From (first)"
                            error={orderErrors.from}
                            testId="sales-report-delivery-from"
                        />
                        <span className="pt-2 text-sm text-muted-foreground">to</span>
                        <DeliveryNoCombobox
                            options={deliveryNos}
                            value={orderFilter.to}
                            onChange={(to) => setOrderFilter((f) => ({...f, to}))}
                            placeholder="To (last)"
                            error={orderErrors.to}
                            testId="sales-report-delivery-to"
                        />
                    </div>

                    <p className="text-sm text-muted-foreground" data-testid="sales-report-summary">
                        {loading
                            ? 'Loading…'
                            : !orderValid
                              ? 'Fix the delivery numbers above.'
                              : orderRows.length === 0
                              ? 'No orders match this filter.'
                              : `${orderRows.length} line${orderRows.length === 1 ? '' : 's'} across ${filteredOrders.length} order${filteredOrders.length === 1 ? '' : 's'} · ${fmt(orderTotalValue)}`}
                    </p>

                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setView('orders')} disabled={loading || !orderValid || orderRows.length === 0}>
                            <Eye className="size-4"/>
                            View
                        </Button>
                        <Button onClick={downloadOrderReport} disabled={orderBusy || loading || !orderValid || orderRows.length === 0}>
                            {orderBusy ? 'Preparing…' : 'Download Excel'}
                        </Button>
                    </div>

                    {orderSaved && <p className="text-sm text-emerald-600">{orderSaved}</p>}
                    {orderError && <p className="text-sm text-destructive">{orderError}</p>}
                </ReportRow>

                <ReportRow
                    icon={<Printer className="size-5 text-muted-foreground"/>}
                    title="Print Delivered Orders"
                    description="Every delivered order, one printable table per order, as a single PDF."
                    open={openId === 'print'}
                    onToggle={() => toggle('print')}
                >
                    <DeliveredOrderSelector value={printSel} onChange={setPrintSel} options={deliveryNos}/>

                    <p className="text-sm text-muted-foreground">
                        {loading
                            ? 'Loading…'
                            : !printValid
                              ? 'Fix the delivery numbers above.'
                              : deliveredOrders.length === 0
                                ? 'No delivered orders match.'
                              : `${deliveredOrders.length} order${deliveredOrders.length === 1 ? '' : 's'} ready to print`}
                    </p>

                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setView('print')} disabled={loading || !printValid || deliveredOrders.length === 0}>
                            <Eye className="size-4"/>
                            View
                        </Button>
                        <Button onClick={downloadDeliveredOrders} disabled={printBusy || loading || !printValid || deliveredOrders.length === 0}>
                            {printBusy ? 'Preparing…' : 'Download PDF'}
                        </Button>
                    </div>

                    {printSaved && <p className="text-sm text-emerald-600">{printSaved}</p>}
                    {printError && <p className="text-sm text-destructive">{printError}</p>}
                </ReportRow>

                <ReportRow
                    icon={<Archive className="size-5 text-muted-foreground"/>}
                    title="Export Delivered Orders (Excel)"
                    description="One Excel file per delivered order, bundled into a single zip."
                    open={openId === 'zip'}
                    onToggle={() => toggle('zip')}
                >
                    <DeliveredOrderSelector value={zipSel} onChange={setZipSel} options={deliveryNos}/>

                    <p className="text-sm text-muted-foreground">
                        {loading
                            ? 'Loading…'
                            : !zipValid
                              ? 'Fix the delivery numbers above.'
                              : zipOrders.length === 0
                                ? 'No delivered orders match.'
                                : `${zipOrders.length} Excel file${zipOrders.length === 1 ? '' : 's'} ready to export`}
                    </p>

                    <Button onClick={downloadDeliveredZip} disabled={zipBusy || loading || !zipValid || zipOrders.length === 0}>
                        {zipBusy ? 'Preparing…' : 'Download ZIP'}
                    </Button>

                    {zipSaved && <p className="text-sm text-emerald-600">{zipSaved}</p>}
                    {zipError && <p className="text-sm text-destructive">{zipError}</p>}
                </ReportRow>
            </div>
        </div>
    );
}
