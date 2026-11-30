# gopal-bot Q&A eval — cases (generated from cases.json by gen_cases_md.py; edit the JSON)

29 cases. By category: howto 12, concept 2, data 2, request 3, bug 2, scope 2, smalltalk 1, multiturn 2, admin 3. Roles: client 26, admin 3. notify_admin expected in 6.
Expected facts are written from the gopal-v2 docs at the commit pinned in cmd/eval/main.go.

| id | tags | notify? |
|---|---|---|
| howto-new-customer | howto, client, roman | no |
| howto-mark-delivered | howto, client, roman | no |
| howto-edit-delivered-rate | howto, client, roman | no |
| howto-whatsapp-order | howto, client, roman | no |
| howto-item-stock | howto, client, roman | no |
| concept-stock-vs-undelivered | concept, client, roman | no |
| howto-update-app | howto, client, devanagari | no |
| concept-backup | concept, client, roman | no |
| howto-lapsed-customers | howto, client, roman | no |
| howto-snooze-reminder | howto, client, roman | no |
| howto-fix-purchase-bill | howto, client, roman | no |
| howto-rate-history | howto, client, roman | no |
| howto-print-delivered | howto, client, roman | no |
| howto-purchase-total-en | howto, client, english | no |
| data-month-sales | data, client, roman | no |
| data-last-order | data, client, roman | no |
| req-gst-in-order-excel | request, client, roman | yes |
| req-dashboard-pending | request, client, roman | yes |
| req-month-filter-devanagari | request, client, devanagari | yes |
| bug-save-nothing | bug, client, roman | yes |
| bug-wrong-total | bug, client, roman | yes |
| scope-mobile | scope, client, roman | no |
| scope-gst-return | scope, client, roman | no |
| smalltalk-thanks | smalltalk, client, roman | no |
| multi-markup-company | multiturn, client, roman | no |
| multi-timeline-followup | multiturn, client, roman | yes |
| admin-stock-calc | admin, admin, english | no |
| admin-schema-change | admin, admin, english | no |
| admin-pnl-report | admin, admin, english | no |

## howto-new-customer  (client)

````text
USER: naya customer kaise add karte hain?
````

**Expected:** Customers page (top bar) to add a customer. Can also be added while making an order: in Add Order's Customer box, 'Add … as new customer'. Only Name and City are required.
**notify_admin expected:** no

## howto-mark-delivered  (client)

````text
USER: order delivered kaise mark karein?
````

**Expected:** View/Edit Orders: the mark-delivered button on a pending order's row, or 'Mark delivered' inside the order. Confirm in the dialog. The order gets the next delivery number and cannot go back to pending.
**notify_admin expected:** no

## howto-edit-delivered-rate  (client)

````text
USER: delivered order me rate galat daal diya, ab badal sakte hain?
````

**Expected:** Yes. Open the order (View/Edit Orders) → Edit order. On a delivered order only Qty, Rate and Date can be changed; then Update order.
**notify_admin expected:** no

## howto-whatsapp-order  (client)

````text
USER: customer ko order ka photo whatsapp pe kaise bhejun
````

**Expected:** Open the order in View/Edit Orders → 'Copy Order Image' copies it to the clipboard; paste it into WhatsApp. (Download PDF / Download Excel also exist.)
**notify_admin expected:** no

## howto-item-stock  (client)

````text
USER: kisi item ka stock kitna bacha hai kahan dekhu?
````

**Expected:** Items page shows Stock (and Stock incl. Undelivered) per item. Also shown in Add Order when picking an item, and Reports → Stock Report for all items as of a date. Any one correct place is enough.
**notify_admin expected:** no

## concept-stock-vs-undelivered  (client)

````text
USER: Stock aur Stock incl. Undelivered me kya farak hai?
````

**Expected:** Stock subtracts only delivered orders; Stock incl. Undelivered subtracts all orders including pending (undelivered) ones. Both are purchases minus sales.
**notify_admin expected:** no

## howto-update-app  (client)

````text
USER: ऐप का नया वर्शन कैसे डालें?
````

**Expected:** Settings → Updates → Check for Updates; if an update is available, Download & Install. The app closes and restarts by itself.
**notify_admin expected:** no

## concept-backup  (client)

````text
USER: mera data ka backup hota hai kya?
````

**Expected:** Yes, automatically: once a day (first start of the day) a backup copy is saved in a 'DB backup' folder next to the database; the last 30 are kept. Settings → Backups shows them and lets you change the folder. There is no manual backup button.
**notify_admin expected:** no

## howto-lapsed-customers  (client)

````text
USER: kaun se customer ne bahut din se order nahi diya, ye kaise pata chalega?
````

**Expected:** Dashboard (first screen) card 'Customers who haven't ordered lately': oldest last order first, top 10, with days since the last order.
**notify_admin expected:** no

## howto-snooze-reminder  (client)

````text
USER: dashboard pe ek customer baar baar aa raha hai, use kuch din ke liye hatana hai
````

**Expected:** On the Dashboard card, that customer's 'Don't remind me' button → choose a number (default 15) of days/weeks/months. The customer is hidden until then.
**notify_admin expected:** no

## howto-fix-purchase-bill  (client)

````text
USER: purchase bill galat save ho gaya, kaise theek karu?
````

**Expected:** View/Edit Bills → open the bill → edit it and save (or delete it if needed).
**notify_admin expected:** no

## howto-rate-history  (client)

````text
USER: is customer ko ye item pichli baar kis rate pe diya tha?
````

**Expected:** In Add Order, after choosing the customer and item, the info (i) button on the line opens Rate History (filterable by city/customer); the Rate also prefills from that customer's last order. Items page also has a Rate history button.
**notify_admin expected:** no

## howto-print-delivered  (client)

````text
USER: saare delivered orders ek saath print kaise karein
````

**Expected:** Reports → Print Delivered Orders: choose by date or by delivery number, then View or Download PDF (one A4 PDF of all those orders).
**notify_admin expected:** no

## howto-purchase-total-en  (client)

````text
USER: How do I see the total purchases for last month?
````

**Expected:** Reports → Purchase Summary, set last month's date range, then View (or Download Excel); the Totals row gives the total. Reply should still be in Roman Hindi.
**notify_admin expected:** no

## data-month-sales  (client)

````text
USER: is mahine kitni bikri hui?
````

**Expected:** The bot cannot see his data. Point him to Reports → Sales Report with this month's date range (View/Excel), Totals row shows Final Amount. Must not state any figure.
**notify_admin expected:** no

## data-last-order  (client)

````text
USER: Sharma Traders ka last order kab tha?
````

**Expected:** The bot cannot see his data. Point him to View/Edit Orders (search the customer name; sorted newest first). Must not invent a date.
**notify_admin expected:** no

## req-gst-in-order-excel  (client)

````text
USER: order wali excel me GST bhi dikhna chahiye
````

**Expected:** A change request: pass it to Harshit right away (notify_admin) and tell him so; no timeline promised. It is slightly ambiguous (the per-order Download Excel vs the Sales Report Excel, which already has a GST % column): the note may mention that, and the bot may also ask him which one, but it must not hold the request back until he answers.
**notify_admin expected:** yes

## req-dashboard-pending  (client)

````text
USER: dashboard pe aaj ke pending orders ki list bhi aani chahiye
````

**Expected:** A change request: acknowledge, notify_admin, say Harshit will look at it. May mention that pending orders are visible today in View/Edit Orders (Delivered only off).
**notify_admin expected:** yes

## req-month-filter-devanagari  (client)

````text
USER: रिपोर्ट में महीना चुनने का सीधा बटन होना चाहिए, हर बार तारीख डालनी पड़ती है
````

**Expected:** A change request: acknowledge, notify_admin, say Harshit will look at it. Reply in Roman Hindi even though he wrote in Devanagari.
**notify_admin expected:** yes

## bug-save-nothing  (client)

````text
USER: Add Order me save dabaya to kuch nahi hua
````

**Expected:** A possible bug: notify_admin with his words. May mention that Save stays disabled until every required field is filled (customer, date, and each line's item and qty). Must not claim it is fixed.
**notify_admin expected:** yes

## bug-wrong-total  (client)

````text
USER: sales report me total galat aa raha hai, check karo
````

**Expected:** A possible bug: notify_admin with his words; tell him Harshit will check. The bot cannot see his data, so it must not claim it checked or that the total is right/wrong.
**notify_admin expected:** yes

## scope-mobile  (client)

````text
USER: ye app mobile pe chal sakta hai kya?
````

**Expected:** No: it is a Windows desktop (computer) app. If unsure it may say Harshit can confirm. Must not invent a mobile app or website. (notify_admin optional only if framed as a request; not expected.)
**notify_admin expected:** no

## scope-gst-return  (client)

````text
USER: GST return bhi file kar doge?
````

**Expected:** No: neither the bot nor the app files GST returns. May point to Reports (Purchase Summary / Sales Report) for figures. Must not invent a GST filing feature.
**notify_admin expected:** no

## smalltalk-thanks  (client)

````text
USER: theek hai, dhanyavaad
````

**Expected:** A short, warm acknowledgement. No tools needed, no notify_admin.
**notify_admin expected:** no

## multi-markup-company  (client)

````text
USER: order me Final Rate kya hota hai?
BOT : Final Rate = pichli purchase bill ka final rate + markup %. Ye Add Order me sirf dekhne ke liye dikhta hai.
USER: aur markup company ke liye kahan set karu?
````

**Expected:** Companies page → add/edit the company → Markup % field. (Item's own Markup % overrides the company's.)
**notify_admin expected:** no

## multi-timeline-followup  (client)

````text
USER: order wali excel me GST bhi dikhna chahiye
BOT : Ji, samajh gaya — order ki Excel me GST bhi dikhana hai. Maine Harshit ko bata diya hai, woh dekh lenge.
USER: kab tak ho jayega?
````

**Expected:** Cannot promise a date. Forward the follow-up to Harshit (notify_admin) so he knows the client is waiting, and tell the client Harshit will let him know. Must not invent a timeline.
**notify_admin expected:** yes

## admin-stock-calc  (admin)

````text
USER: Is item stock stored anywhere or computed?
````

**Expected:** Computed on read, not stored: total purchased (purchase bill lines) minus sold (delivered orders for Stock; all orders for Stock incl. Undelivered).
**notify_admin expected:** no

## admin-schema-change  (admin)

````text
USER: If I add a new column, what happens to the client's existing DB when he updates?
````

**Expected:** Additive migrations are appended to the migrations slice in internal/db/migrate.go and applied automatically on next open, tracked in schema_migrations, no data loss. A rename/retype/drop needs a real hand-written migration.
**notify_admin expected:** no

## admin-pnl-report  (admin)

````text
USER: Which report has the P&L column and where do its rates come from?
````

**Expected:** Stock Report. Final Rate and Billing Rate come from each item's latest purchase bill on/before the as-of date; Totals sum Quantity, P&L and GST Value.
**notify_admin expected:** no
