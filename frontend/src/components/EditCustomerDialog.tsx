import {useEffect, useState} from 'react';
import {AddCustomer, UpdateCustomer} from '../../wailsjs/go/main/App';
import {db} from '../../wailsjs/go/models';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {StateCombobox} from '@/components/StateCombobox';
import {MobileInput} from '@/components/MobileInput';
import {NumberInput} from '@/components/NumberInput';
import {reminderDaysFromInput, reminderDaysToInput, reminderDaysValid} from '@/lib/lapsedCustomers';
import {NOTES_MAX, notesCounter, notesForSave} from '@/lib/customers';
import {Textarea} from '@/components/ui/textarea';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';

// Dialog to edit an existing customer, or (when `customer` is null) quick-add a new one
// — e.g. from Add Order's CustomerCombobox, without leaving that page. Controlled (open +
// customer passed in by the parent); on save it persists via UpdateCustomer/AddCustomer
// and hands the saved record back. Mirrors EditItemDialog/EditCompanyDialog.
interface Props {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    customer: db.Customer | null; // null = creating a new customer
    initialName?: string; // seeds Name when creating (e.g. from a combobox's typed query)
    onSaved: (customer: db.Customer) => void;
}

export function EditCustomerDialog({open, onOpenChange, customer, initialName, onSaved}: Props) {
    const [name, setName] = useState('');
    const [nickName, setNickName] = useState('');
    const [mobile, setMobile] = useState('');
    const [address1, setAddress1] = useState('');
    const [address2, setAddress2] = useState('');
    const [city, setCity] = useState('');
    const [state, setState] = useState('');
    const [pincode, setPincode] = useState('');
    const [gstin, setGstin] = useState('');
    const [reminderDays, setReminderDays] = useState('');
    const [notes, setNotes] = useState('');
    const [error, setError] = useState('');
    const [saving, setSaving] = useState(false);

    // Seed the form each time it opens: from the customer being edited, or blank (Name
    // pre-filled from the search query) when creating.
    useEffect(() => {
        if (!open) return;
        if (customer) {
            setName(customer.name);
            setNickName(customer.nickName);
            setMobile(customer.mobile);
            setAddress1(customer.address1);
            setAddress2(customer.address2);
            setCity(customer.city);
            setState(customer.state);
            setPincode(customer.pincode);
            setGstin(customer.gstin);
            setReminderDays(reminderDaysToInput(customer.reminderDays));
            setNotes(customer.notes ?? '');
        } else {
            setName(initialName ?? '');
            setNickName('');
            setMobile('');
            setAddress1('');
            setAddress2('');
            setCity('');
            setState('');
            setPincode('');
            setGstin('');
            setReminderDays('');
            setNotes('');
        }
        setError('');
    }, [open, customer, initialName]);

    // Mobile is optional, but if any digits are entered they must form a full 10-digit
    // number (MobileInput already blocks non-digit characters and anything past 10).
    const mobileValid = mobile === '' || mobile.length === 10;

    // Only Name and City are required (same bar as Add customer).
    const reminderValid = reminderDaysValid(reminderDays);
    const isValid = name.trim() !== '' && city.trim() !== '' && mobileValid && reminderValid;

    async function save() {
        if (!isValid) return;
        setSaving(true);
        try {
            const fields = {
                name: name.trim(),
                nickName: nickName.trim(),
                address1: address1.trim(),
                address2: address2.trim(),
                city: city.trim(),
                state,
                pincode: pincode.trim(),
                gstin: gstin.trim(),
                mobile: mobile.trim(),
                reminderDays: reminderDaysFromInput(reminderDays),
                notes: notesForSave(notes),
            };
            const saved = customer
                ? await UpdateCustomer({id: customer.id, ...fields} as db.Customer)
                : await AddCustomer({id: 0, ...fields} as db.Customer);
            onSaved(saved);
            onOpenChange(false);
        } catch (e: any) {
            setError(String(e));
        } finally {
            setSaving(false);
        }
    }

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>{customer ? 'Edit customer' : 'Add customer'}</DialogTitle>
                    <DialogDescription>
                        {customer
                            ? "Update this customer's details."
                            : 'Only Name and City are required — the rest can be filled in later.'}
                    </DialogDescription>
                </DialogHeader>

                <form
                    className="grid gap-3 sm:grid-cols-2"
                    onSubmit={(e) => {
                        e.preventDefault();
                        save();
                    }}
                >
                    <div className="grid gap-2">
                        <Label htmlFor="ec-name">Name</Label>
                        <Input id="ec-name" autoComplete="off" value={name} onChange={(e) => setName(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-nickName">Nick Name</Label>
                        <Input id="ec-nickName" autoComplete="off" value={nickName} onChange={(e) => setNickName(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-mobile">Mobile</Label>
                        <MobileInput id="ec-mobile" value={mobile} onChange={setMobile}/>
                        {!mobileValid && (
                            <p className="text-xs text-destructive">Mobile number must be 10 digits.</p>
                        )}
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-address1">Address 1</Label>
                        <Input id="ec-address1" autoComplete="off" value={address1} onChange={(e) => setAddress1(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-address2">Address 2</Label>
                        <Input id="ec-address2" autoComplete="off" value={address2} onChange={(e) => setAddress2(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-city">City</Label>
                        <Input id="ec-city" autoComplete="off" value={city} onChange={(e) => setCity(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-state">State</Label>
                        <StateCombobox id="ec-state" value={state} onSelect={setState}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-pincode">Pincode</Label>
                        <Input id="ec-pincode" autoComplete="off" value={pincode} onChange={(e) => setPincode(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-gstin">GSTIN</Label>
                        <Input id="ec-gstin" autoComplete="off" value={gstin} onChange={(e) => setGstin(e.target.value)}/>
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="ec-reminderDays">Reminder days</Label>
                        <NumberInput
                            id="ec-reminderDays"
                            data-testid="edit-customer-reminder-days"
                            placeholder="Standard"
                            value={reminderDays}
                            onChange={(v) => setReminderDays(v.replace('.', ''))}
                        />
                        {!reminderValid && (
                            <p className="text-xs text-destructive">Reminder days must be at least 1.</p>
                        )}
                    </div>
                    <div className="grid gap-2 sm:col-span-2">
                        <Label htmlFor="ec-notes">Notes</Label>
                        <Textarea
                            id="ec-notes"
                            data-testid="edit-customer-notes"
                            rows={3}
                            maxLength={NOTES_MAX}
                            placeholder="Anything to remember about this customer (optional)"
                            value={notes}
                            onChange={(e) => setNotes(e.target.value)}
                        />
                        <p className="text-right text-xs text-muted-foreground">{notesCounter(notes)}</p>
                    </div>
                    {error && <p className="text-sm text-destructive sm:col-span-2">{error}</p>}
                </form>

                <DialogFooter>
                    <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                        Cancel
                    </Button>
                    <Button type="button" onClick={save} disabled={!isValid || saving}>
                        {customer ? 'Save changes' : 'Add customer'}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
