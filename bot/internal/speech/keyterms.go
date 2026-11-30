package speech

// AppKeyterms biases speech-to-text toward the app's own vocabulary (Sarvam allows up
// to 50 terms of ≤ 64 characters). Screen, report and column names from gopal-v2's
// UI.md, plus a few words the client uses for them.
var AppKeyterms = []string{
	"Dashboard", "Add Purchase Bill", "View/Edit Bills", "Purchase Bill", "Add Order", "View/Edit Orders",
	"Items", "Companies", "Customers", "Reports", "Settings",
	"Sales Report", "Purchase Summary", "Stock Report", "Print Delivered Orders", "Export Delivered Orders",
	"Final Rate", "Last Final Rate", "Billing Rate", "Markup", "Rate History", "Final Amount",
	"GST", "HSN", "Pack Size", "Tax Qty", "D Qty", "Discount", "Stock incl. Undelivered",
	"Delivered", "Pending", "Delivery number", "Copy Order Image", "WhatsApp", "Download Excel", "Excel", "PDF",
	"Check for Updates", "Backup", "Don't remind me", "Harshit",
}
