import {useEffect, useMemo, useRef, useState} from 'react';
import {useParams, useNavigate} from 'react-router-dom';
import {Plus, Trash2, Save, Info, Calendar as CalendarIcon, CheckCircle2} from 'lucide-react';
import {
    ListCustomers,
    ListPurchaseBills,
    ListItems,
    ListCompanies,
    AddSalesOrder,
    GetSalesOrder,
    UpdateSalesOrder,
    UpdateDeliveredSalesOrder,
    GetItemRateHistory,
    MarkSalesOrderDelivered,
} from '../../wailsjs/go/main/App';
import {db} from '../../wailsjs/go/models';
import {Button, buttonVariants} from '@/components/ui/button';
import {Label} from '@/components/ui/label';
import {
    AlertDialog,
    AlertDialogAction,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import {Card, CardContent} from '@/components/ui/card';
import {Badge} from '@/components/ui/badge';
import {ItemCombobox} from '@/components/ItemCombobox';
import {NewItemDialog} from '@/components/NewItemDialog';
import {CustomerCombobox} from '@/components/CustomerCombobox';
import {EditCustomerDialog} from '@/components/EditCustomerDialog';
import {RateHistoryDialog} from '@/components/RateHistoryDialog';
import {MarkDeliveredDialog} from '@/components/MarkDeliveredDialog';
import {NumberInput} from '@/components/NumberInput';
import {useUnsavedChanges} from '@/components/UnsavedChanges';
import {Calendar} from '@/components/ui/calendar';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {Input} from '@/components/ui/input';
import {cn} from '@/lib/utils';
import {num, fmt, fmtQty} from '@/lib/purchaseBill';
import {calcOrderLine} from '@/lib/salesOrder';
import {applyMarkup, effectiveMarkup, finalRateByItem, isBelowFinalRate, lineFinalRate} from '@/lib/markup';
import {formatDate, todayDate, parseDate, displayDate} from '@/lib/date';

// Add Order — first piece of the Order Book / Sales feature. Header (Customer, Date)
// plus searchable line items; closely mirrors Add Purchase Bill, adapted since items
// aren't scoped to anything here (a sales order has no "company" the way a purchase bill
// does) and a line's Rate prefills from the customer's own rate history for that item.
// Also serves as the order editor (/orders/:id/edit), same dual-purpose pattern as
// AddPurchaseBill.tsx.

interface Line {
    id: number;
    item: db.Item | null;
    rate: string;
    qty: string;
    // Pack size for this specific line — defaults to the item's master pack size on
    // selection, but is editable (a "custom pack size", for a carton physically packed
    // differently than standard). This value drives the line's own amount directly, no
    // separate deduction bookkeeping on screen — see lib/salesOrder.ts's buildOrderExportGroups
    // for the export-only "Less" reformatting.
    packSize: string;
    // Cached at item-selection time so the info button doesn't need to re-fetch — the
    // full item history across every customer, not just the one currently selected.
    rateHistory: db.ItemRateHistoryEntry[];
}

function blankLine(id: number): Line {
    return {id, item: null, rate: '', qty: '', packSize: '', rateHistory: []};
}

// Mandatory line fields are the item plus Rate and Qty. A line is "touched" once any
// field has content, and "complete" only when every mandatory field is filled.
function lineTouched(l: Line): boolean {
    return l.item !== null || [l.rate, l.qty].some((v) => v.trim() !== '');
}

function lineComplete(l: Line): boolean {
    return l.item !== null && [l.rate, l.qty].every((v) => v.trim() !== '');
}

// True when the line's pack size has been edited away from its item's master value.
function isCustomPackSize(l: Line): boolean {
    return l.item !== null && l.packSize.trim() !== '' && num(l.packSize) !== l.item.packSize;
}

function calc(line: Line) {
    return calcOrderLine({
        rate: num(line.rate),
        qty: num(line.qty),
        packSize: line.packSize.trim() !== '' ? num(line.packSize) : (line.item?.packSize ?? 0),
    });
}

function sortByDateDesc(history: db.ItemRateHistoryEntry[]): db.ItemRateHistoryEntry[] {
    return [...history].sort(
        (a, b) => (parseDate(b.date)?.getTime() ?? 0) - (parseDate(a.date)?.getTime() ?? 0),
    );
}

export function AddOrder() {
    const {id} = useParams();
    const editId = id ? Number(id) : null;
    const navigate = useNavigate();

    const [customer, setCustomer] = useState<db.Customer | null>(null);
    const [date, setDate] = useState(todayDate());
    const [dateOpen, setDateOpen] = useState(false);
    // 0 until delivered; a delivered order is frozen apart from Qty, Rate, and Date.
    const [deliveryNo, setDeliveryNo] = useState(0);
    const delivered = deliveryNo > 0;
    const [confirmDeliver, setConfirmDeliver] = useState(false);
    const [lines, setLines] = useState<Line[]>([blankLine(1)]);
    const [nextId, setNextId] = useState(2);
    const lastRowRef = useRef<HTMLTableRowElement>(null);

    // Items are global here (not scoped to anything), unlike Add Purchase Bill.
    const [customersCache, setCustomersCache] = useState<db.Customer[]>([]);
    const [items, setItems] = useState<db.Item[]>([]);
    const [companies, setCompanies] = useState<db.Company[]>([]);

    const [itemDialog, setItemDialog] = useState<{open: boolean; lineId: number | null; name: string}>({
        open: false,
        lineId: null,
        name: '',
    });
    const [customerDialog, setCustomerDialog] = useState<{open: boolean; name: string}>({
        open: false,
        name: '',
    });
    const [historyLineId, setHistoryLineId] = useState<number | null>(null);
    // A customer switch the user has picked but not yet resolved (lines already have
    // items, so we ask whether to recalculate their rates or leave them as-is).
    const [pendingCustomer, setPendingCustomer] = useState<db.Customer | null>(null);
    // Bumped to force the customer combobox to re-sync its text to `customer` after a
    // cancelled switch.
    const [customerComboKey, setCustomerComboKey] = useState(0);

    const [error, setError] = useState('');
    const [saved, setSaved] = useState('');
    // itemId → final rate from the item's latest purchase bill (no entry = never purchased).
    const [finalRates, setFinalRates] = useState<Map<number, number>>(new Map());
    const {setDirty} = useUnsavedChanges();

    // Cache customers/items/companies (and each item's latest final rate) once on load.
    useEffect(() => {
        ListCustomers().then(setCustomersCache).catch((e) => setError(String(e)));
        ListItems().then(setItems).catch((e) => setError(String(e)));
        ListCompanies().then(setCompanies).catch((e) => setError(String(e)));
        ListPurchaseBills().then((b) => setFinalRates(finalRateByItem(b))).catch((e) => setError(String(e)));
    }, []);

    // /orders/new and /orders/:id/edit share this component, so React Router doesn't
    // remount it when navigating between them (same element at the same route position) —
    // only `editId` changes. Without this, leaving an edit (e.g. via "Add Order" in the
    // nav, discarding unsaved changes) would land on a blank-looking route that's actually
    // still holding the previous order's data. Reset to a clean form whenever we're not
    // (or no longer) editing; the edit-mode effect below repopulates it when editId is set.
    useEffect(() => {
        if (editId != null) return;
        setCustomer(null);
        setDate(todayDate());
        setDeliveryNo(0);
        setConfirmDeliver(false);
        setLines([blankLine(1)]);
        setNextId(2);
        setHistoryLineId(null);
        setPendingCustomer(null);
        setError('');
        setSaved('');
    }, [editId]);

    // Edit mode: load the order once and prefill the whole form (header + lines). Fetches
    // its own customers/items rather than relying on the cache effect above (avoids a
    // load-order race) — Customer must be resolved from a *real* db.Customer here, not a
    // partial reconstruction, since CustomerCombobox dereferences nickName/city directly.
    useEffect(() => {
        if (editId == null) return;
        let cancelled = false;
        (async () => {
            try {
                const order = await GetSalesOrder(editId);
                const [custs, its] = await Promise.all([ListCustomers(), ListItems()]);
                if (cancelled) return;
                setCustomersCache(custs);
                setItems(its);
                const itemById = new Map(its.map((it) => [it.id, it]));
                setCustomer(
                    custs.find((c) => c.id === order.customerId) ??
                        ({
                            id: order.customerId,
                            name: order.customerName,
                            nickName: '',
                            address1: '',
                            address2: '',
                            city: '',
                            state: '',
                            pincode: '',
                            gstin: '',
                            mobile: '',
                        } as db.Customer),
                );
                setDate(displayDate(order.date));
                setDeliveryNo(order.deliveryNo);
                const prefilled: Line[] = order.items.map((oi, i) => ({
                    id: i + 1,
                    item: itemById.get(oi.itemId) ?? null,
                    rate: String(oi.rate),
                    qty: String(oi.qty),
                    packSize: String(oi.customPackSize || oi.itemPackSize),
                    rateHistory: [],
                }));
                setLines(prefilled.length ? prefilled : [blankLine(1)]);
                setNextId(prefilled.length + 1);

                // Fetch (but don't use to re-prefill) rate history for each line, so the
                // info button works immediately without needing to reselect the item.
                prefilled.forEach((l) => {
                    if (!l.item) return;
                    GetItemRateHistory(l.item.id)
                        .then((h) => updateLine(l.id, {rateHistory: sortByDateDesc(h)}))
                        .catch((e: any) => setError(String(e)));
                });
            } catch (e: any) {
                if (!cancelled) setError(String(e));
            }
        })();
        return () => {
            cancelled = true;
        };
    }, [editId]);

    // The form is valid (Save enabled) when a customer is chosen, the date is real, at
    // least one line is complete, and no partially-filled line is left over.
    const headerComplete = customer !== null && parseDate(date) !== undefined;
    const isValid =
        headerComplete &&
        lines.some(lineComplete) &&
        lines.every((l) => !lineTouched(l) || lineComplete(l));

    // Has the user entered anything worth warning about before leaving the page?
    const isDirty = customer !== null || lines.some(lineTouched);

    useEffect(() => {
        setDirty(isDirty);
    }, [isDirty, setDirty]);

    // Clear the guard if we unmount.
    useEffect(() => () => setDirty(false), [setDirty]);

    // Scroll the newest row into view whenever a line is added.
    useEffect(() => {
        lastRowRef.current?.scrollIntoView({behavior: 'smooth', block: 'center'});
    }, [lines.length]);

    // Final Rate column: the item's latest purchase-bill final rate plus its effective markup
    // (item's own %, else the company's, else none). "—" when there is no item or no bill yet.
    function finalWithMarkup(item: db.Item | null) {
        const base = item ? finalRates.get(item.id) : undefined;
        if (!item || base === undefined) return '—';
        const markup = effectiveMarkup(item);
        return (
            <>
                {fmt(applyMarkup(base, markup))}
                {markup !== 0 && <span className="block text-xs">+{markup}%</span>}
            </>
        );
    }

    function updateLine(id: number, patch: Partial<Line>) {
        setLines((prev) => prev.map((l) => (l.id === id ? {...l, ...patch} : l)));
    }

    function addLine() {
        setLines((prev) => [...prev, blankLine(nextId)]);
        setNextId((n) => n + 1);
    }

    function removeLine(id: number) {
        setLines((prev) => (prev.length > 1 ? prev.filter((l) => l.id !== id) : prev));
        if (historyLineId === id) setHistoryLineId(null);
    }

    // Selecting an item fetches its full rate history (every customer, for the info
    // button) and prefills Rate from whichever of those rows is the currently selected
    // customer's latest (if any). Fires once — doesn't retroactively refresh if the
    // customer is changed afterward (see recalculateRates for that path).
    async function selectItem(lineId: number, item: db.Item) {
        updateLine(lineId, {item, packSize: String(item.packSize), rateHistory: []});
        try {
            const history = sortByDateDesc(await GetItemRateHistory(item.id));
            const forCustomer = customer ? history.filter((h) => h.customerId === customer.id) : [];
            updateLine(lineId, {
                rateHistory: history,
                rate: forCustomer.length ? String(forCustomer[0].rate) : '',
            });
        } catch (e: any) {
            setError(String(e));
        }
    }

    function openNewItem(lineId: number, name: string) {
        setItemDialog({open: true, lineId, name});
    }

    function onItemCreated(created: db.Item) {
        setItems((prev) => [...prev, created]);
        if (itemDialog.lineId !== null) selectItem(itemDialog.lineId, created);
    }

    function onCustomerCreated(created: db.Customer) {
        setCustomersCache((prev) => [...prev, created]);
        requestCustomer(created);
    }

    // Route every customer change here. If lines already have items and the customer
    // actually changes, ask whether to recalculate rates for the new customer or leave
    // them as-is; otherwise apply directly.
    function requestCustomer(next: db.Customer) {
        if (customer && next.id !== customer.id && lines.some((l) => l.item !== null)) {
            setPendingCustomer(next);
        } else {
            setCustomer(next);
        }
    }

    function keepRates() {
        if (pendingCustomer) setCustomer(pendingCustomer);
        setPendingCustomer(null);
    }

    // Each line's rateHistory already holds the full item history (every customer), so
    // recalculating for a new customer is just a client-side re-filter — no backend call.
    function recalculateRates() {
        const next = pendingCustomer;
        if (!next) return;
        setCustomer(next);
        setPendingCustomer(null);
        setLines((prev) =>
            prev.map((l) => {
                if (!l.item) return l;
                const forCustomer = l.rateHistory.filter((h) => h.customerId === next.id);
                return {...l, rate: forCustomer.length ? String(forCustomer[0].rate) : ''};
            }),
        );
    }

    // Totals: just Qty and Final Amount, per the client's ask.
    const totals = lines.reduce(
        (acc, l) => {
            acc.qty += num(l.qty);
            acc.finalAmount += calc(l).finalAmount;
            return acc;
        },
        {qty: 0, finalAmount: 0},
    );

    async function handleSubmit(e: React.FormEvent) {
        e.preventDefault();
        setError('');
        setSaved('');

        if (!customer) {
            setError('Choose a customer.');
            return;
        }

        const filled = lines.filter((l) => l.item !== null);
        if (filled.length === 0) {
            setError('Add at least one line item.');
            return;
        }

        const order = {
            id: editId ?? 0,
            customerId: customer.id,
            customerName: customer.name,
            date: date.trim(),
            items: filled.map((l) => ({
                itemId: l.item!.id,
                rate: num(l.rate),
                qty: num(l.qty),
                customPackSize: isCustomPackSize(l) ? num(l.packSize) : 0,
            })),
        };

        try {
            if (editId != null) {
                // Edit mode. A delivered order is frozen apart from Qty, Rate, and Date, so
                // it goes through the narrow update path; everything else is a complete
                // overwrite.
                if (delivered) {
                    await UpdateDeliveredSalesOrder(order as db.SalesOrder);
                } else {
                    await UpdateSalesOrder(order as db.SalesOrder);
                }
                setDirty(false);
                navigate('/orders');
                return;
            }
            const result = await AddSalesOrder(order as db.SalesOrder);
            setSaved(`Saved order #${result.id} with ${result.items.length} item(s).`);
            setCustomer(null);
            setDate(todayDate());
            setLines([blankLine(nextId)]);
            setNextId((n) => n + 1);
            // Refresh cached items so their Stock reflects the order just saved.
            ListItems().then(setItems).catch((e) => setError(String(e)));
        } catch (err: any) {
            setError(String(err));
        }
    }

    const historyLine = lines.find((l) => l.id === historyLineId) ?? null;

    // Marking delivered is a direct, immediate write independent of the form's Save flow —
    // it doesn't touch customer/date/lines state, doesn't interact with the unsaved-changes
    // guard, and doesn't navigate away. One-way, so it's confirmed first.
    async function markDelivered() {
        if (editId == null) return;
        try {
            const updated = await MarkSalesOrderDelivered(editId);
            setDeliveryNo(updated.deliveryNo);
            setSaved(`Order marked delivered as #${updated.deliveryNo}.`);
        } catch (e: any) {
            setError(String(e));
        }
    }

    return (
        <form onSubmit={handleSubmit} className="space-y-4">
            {editId != null && (
                <div className="flex items-center justify-between gap-3">
                    <div className="flex items-center gap-2">
                        <h1 className="text-base font-semibold tracking-tight">Edit order</h1>
                        {delivered && <Badge variant="default">Delivered #{deliveryNo}</Badge>}
                    </div>
                    {delivered ? (
                        <p className="text-sm text-muted-foreground">
                            Delivered — only Qty, Rate, and Date can be changed.
                        </p>
                    ) : (
                        <Button type="button" variant="outline" size="sm" onClick={() => setConfirmDeliver(true)}>
                            <CheckCircle2 className="size-4"/>
                            Mark delivered
                        </Button>
                    )}
                </div>
            )}
            <Card>
                <CardContent>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="grid gap-2">
                            <Label htmlFor="customer" className="sr-only">Customer</Label>
                            <CustomerCombobox
                                key={customerComboKey}
                                id="customer"
                                customers={customersCache}
                                value={customer}
                                onSelect={requestCustomer}
                                onAddNew={(name) => setCustomerDialog({open: true, name})}
                                disabled={delivered}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="date" className="sr-only">Date</Label>
                            <div className="relative">
                                <Input
                                    id="date"
                                    placeholder="dd-mmm-yy"
                                    autoComplete="off"
                                    className="pr-9"
                                    value={date}
                                    onChange={(e) => setDate(e.target.value)}
                                />
                                <Popover open={dateOpen} onOpenChange={setDateOpen}>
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
                                            selected={parseDate(date)}
                                            defaultMonth={parseDate(date)}
                                            onSelect={(d) => {
                                                if (d) {
                                                    setDate(formatDate(d));
                                                    setDateOpen(false);
                                                }
                                            }}
                                        />
                                    </PopoverContent>
                                </Popover>
                            </div>
                        </div>
                    </div>
                </CardContent>
            </Card>

            <Card>
                <CardContent className="space-y-4">
                    <div className="overflow-x-auto">
                        <table className="w-full border-separate border-spacing-0 text-sm">
                            <thead>
                                <tr className="text-center align-bottom text-muted-foreground [&>th]:px-1.5 [&>th]:pb-2 [&>th]:font-medium [&>th]:leading-tight">
                                    <th className="text-left">Item</th>
                                    <th className="w-14">Qty</th>
                                    <th className="w-20">Pack Size</th>
                                    <th className="w-10">GST %</th>
                                    <th className="w-14">HSN</th>
                                    <th className="w-16">Stock</th>
                                    <th className="w-20">Stock incl. Undelivered</th>
                                    <th className="w-24">Final Rate</th>
                                    <th className="w-20">Rate</th>
                                    <th className="w-24 bg-muted/50">Final Amount</th>
                                    <th className="w-8"/>
                                    <th className="w-8"/>
                                </tr>
                            </thead>
                            <tbody className="[&>tr>td]:px-2 [&>tr>td]:py-1.5 [&>tr>td]:align-middle">
                                {lines.map((line, i) => {
                                    const c = calc(line);
                                    // Red border round the whole row when selling below Final Rate.
                                    const belowCost = isBelowFinalRate(line.rate, lineFinalRate(line.item, finalRates));
                                    return (
                                        <tr
                                            key={line.id}
                                            ref={i === lines.length - 1 ? lastRowRef : undefined}
                                            className={cn('border-t', belowCost && 'outline outline-2 -outline-offset-2 outline-red-500')}
                                            data-testid={`order-line-${i}`}
                                            data-below-cost={belowCost || undefined}
                                        >
                                            <td>
                                                <ItemCombobox
                                                    items={items}
                                                    value={line.item}
                                                    onSelect={(item) => selectItem(line.id, item)}
                                                    onAddNew={(name) => openNewItem(line.id, name)}
                                                    disabled={!customer || delivered}
                                                    placeholder={customer ? 'Search item…' : 'Select a customer first'}
                                                    showCompany
                                                    className="w-72"
                                                />
                                            </td>
                                            <td>
                                                <NumberInput
                                                    className="w-14 text-right"
                                                    value={line.qty}
                                                    onChange={(v) => updateLine(line.id, {qty: v})}
                                                />
                                            </td>
                                            <td>
                                                <div className="flex items-center justify-end gap-1">
                                                    {isCustomPackSize(line) && (
                                                        <Badge variant="secondary" className="px-1 text-[10px]">
                                                            Custom
                                                        </Badge>
                                                    )}
                                                    <NumberInput
                                                        className="w-14 text-right"
                                                        value={line.packSize}
                                                        onChange={(v) => updateLine(line.id, {packSize: v})}
                                                        disabled={!line.item || delivered}
                                                    />
                                                </div>
                                            </td>
                                            <td className="text-right tabular-nums text-muted-foreground">
                                                {line.item ? line.item.gstPercent : '—'}
                                            </td>
                                            <td className="text-right tabular-nums text-muted-foreground">
                                                {line.item ? line.item.hsn : '—'}
                                            </td>
                                            <td className="text-right tabular-nums text-muted-foreground">
                                                {line.item ? fmtQty(line.item.stockDelivered) : '—'}
                                            </td>
                                            <td className="text-right tabular-nums text-muted-foreground">
                                                {line.item ? fmtQty(line.item.stockInclUndelivered) : '—'}
                                            </td>
                                            <td className="text-right tabular-nums text-muted-foreground">
                                                {finalWithMarkup(line.item)}
                                            </td>
                                            <td>
                                                <NumberInput
                                                    className="w-20 text-right"
                                                    data-testid={`order-rate-${i}`}
                                                    value={line.rate}
                                                    onChange={(v) => updateLine(line.id, {rate: v})}
                                                />
                                            </td>
                                            <td className="text-right tabular-nums bg-muted/50 font-medium">
                                                {fmt(c.finalAmount)}
                                            </td>
                                            <td>
                                                <Button
                                                    type="button" variant="ghost" size="icon"
                                                    className="text-muted-foreground"
                                                    disabled={!line.item}
                                                    aria-label="Rate history"
                                                    onClick={() => setHistoryLineId(line.id)}
                                                >
                                                    <Info className="size-4"/>
                                                </Button>
                                            </td>
                                            {/* Keep the cell even when delivered, so the column
                                                count stays in step with the totals row. */}
                                            <td>
                                                {!delivered && (
                                                    <Button
                                                        type="button" variant="ghost" size="icon"
                                                        className="text-muted-foreground hover:text-destructive"
                                                        disabled={lines.length === 1}
                                                        onClick={() => removeLine(line.id)}
                                                    >
                                                        <Trash2 className="size-4"/>
                                                    </Button>
                                                )}
                                            </td>
                                        </tr>
                                    );
                                })}
                            </tbody>
                            <tfoot>
                                <tr className="border-t-2 font-medium [&>td]:px-2 [&>td]:py-2 [&>td]:tabular-nums">
                                    <td/>
                                    <td className="text-right">{fmtQty(totals.qty)}</td>
                                    <td colSpan={7} className="text-right text-muted-foreground">Totals</td>
                                    <td className="text-right bg-muted/50">{fmt(totals.finalAmount)}</td>
                                    <td colSpan={2}/>
                                </tr>
                            </tfoot>
                        </table>
                    </div>

                    {!delivered && (
                        <div className="flex items-center gap-3">
                            <Button type="button" variant="outline" size="sm" onClick={addLine}>
                                <Plus className="size-4"/>
                                Add row
                            </Button>
                            <p className="text-xs text-muted-foreground">
                                Rate prefills from this customer's last order for the item, if any.
                            </p>
                        </div>
                    )}
                </CardContent>
            </Card>

            <div className="flex items-center justify-center gap-3">
                {error && <p className="text-sm text-destructive">{error}</p>}
                {saved && <p className="text-sm text-emerald-600">{saved}</p>}
                <Button type="submit" disabled={!isValid}>
                    <Save className="size-4"/>
                    {editId != null ? 'Update order' : 'Save order'}
                </Button>
            </div>

            <NewItemDialog
                open={itemDialog.open}
                initialName={itemDialog.name}
                companies={companies}
                defaultCompany={null}
                onOpenChange={(open) => setItemDialog((d) => ({...d, open}))}
                onCreated={onItemCreated}
            />

            <EditCustomerDialog
                open={customerDialog.open}
                customer={null}
                initialName={customerDialog.name}
                onOpenChange={(open) => setCustomerDialog((d) => ({...d, open, name: open ? d.name : ''}))}
                onSaved={onCustomerCreated}
            />

            <MarkDeliveredDialog
                open={confirmDeliver}
                onOpenChange={setConfirmDeliver}
                orderId={editId ?? 0}
                customerName={customer?.name ?? ''}
                onConfirm={markDelivered}
            />

            <RateHistoryDialog
                open={historyLineId !== null}
                onOpenChange={(open) => !open && setHistoryLineId(null)}
                itemName={historyLine?.item?.name ?? ''}
                history={historyLine?.rateHistory ?? []}
                initialCity={customer?.city}
                initialCustomerId={customer?.id}
            />

            {/* Changing customer with items already on the order: offer to refresh rates
                from the new customer's history, or leave them as entered. */}
            <AlertDialog
                open={pendingCustomer !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        // Cancelled: drop the pending switch and re-sync the combobox text.
                        setPendingCustomer(null);
                        setCustomerComboKey((k) => k + 1);
                    }
                }}
            >
                <AlertDialogContent>
                    <AlertDialogHeader>
                        <AlertDialogTitle>Change customer?</AlertDialogTitle>
                        <AlertDialogDescription>
                            This order already has rates filled in. Recalculate them for{' '}
                            <span className="font-medium text-foreground">{pendingCustomer?.name}</span>{' '}
                            using their rate history, or keep the current rates as they are?
                        </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                        <AlertDialogCancel>Cancel</AlertDialogCancel>
                        <AlertDialogAction variant="outline" onClick={keepRates}>
                            Keep current rates
                        </AlertDialogAction>
                        <AlertDialogAction onClick={recalculateRates}>
                            Recalculate rates
                        </AlertDialogAction>
                    </AlertDialogFooter>
                </AlertDialogContent>
            </AlertDialog>
        </form>
    );
}
