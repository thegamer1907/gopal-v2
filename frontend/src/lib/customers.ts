import {db} from '../../wailsjs/go/models';

// Customer-master helpers shared by the Customers page and EditCustomerDialog.

// NOTES_MAX caps a customer's Notes (issue #12); the Go side (db.NotesMaxLen) refuses longer.
// The textarea's maxLength enforces it while typing, so Add/Save validation is unchanged.
export const NOTES_MAX = 500;

// notesCounter is the small "n/500" hint under the Notes box.
export function notesCounter(notes: string): string {
    return `${notes.length}/${NOTES_MAX}`;
}

// notesForSave trims the box's text and keeps it within the cap (pasted text included).
export function notesForSave(notes: string): string {
    return notes.trim().slice(0, NOTES_MAX);
}

// filterCustomers is the Customers page search: case-insensitive "contains" across every
// identifying field (name, nick name, city, mobile, GSTIN) and the Notes.
export function filterCustomers(customers: db.Customer[], search: string): db.Customer[] {
    const q = search.trim().toLowerCase();
    if (!q) return customers;
    return customers.filter((c) =>
        [c.name, c.nickName, c.city, c.mobile, c.gstin, c.notes ?? ''].some((f) => f.toLowerCase().includes(q)),
    );
}
