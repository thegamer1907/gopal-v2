-- gopal-v2 database snapshot (fake seed data). Recreate with: sqlite3 x.db < this-file
PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE companies (
			id   INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE
		, markup_percent REAL);
INSERT INTO "companies" VALUES(1,'Sharma Traders',5.0);
INSERT INTO "companies" VALUES(2,'Gupta Foods Pvt Ltd',NULL);
INSERT INTO "companies" VALUES(3,'Mehta Snacks',3.0);
INSERT INTO "companies" VALUES(4,'Verma Confectionery',NULL);
INSERT INTO "companies" VALUES(5,'Kapoor Agencies',4.0);
CREATE TABLE customer_snoozes (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			customer_id INTEGER NOT NULL UNIQUE,
			snoozed_on  TEXT NOT NULL,
			amount      INTEGER NOT NULL,
			unit        TEXT NOT NULL,
			FOREIGN KEY (customer_id) REFERENCES customers(id) ON DELETE CASCADE
		);
CREATE TABLE customers (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT NOT NULL,
			nick_name  TEXT NOT NULL DEFAULT '',
			address1   TEXT NOT NULL DEFAULT '',
			address2   TEXT NOT NULL DEFAULT '',
			city       TEXT NOT NULL DEFAULT '',
			state      TEXT NOT NULL DEFAULT '',
			pincode    TEXT NOT NULL DEFAULT '',
			gstin      TEXT NOT NULL DEFAULT '',
			mobile     TEXT NOT NULL DEFAULT ''
		, reminder_days INTEGER, notes TEXT NOT NULL DEFAULT '');
INSERT INTO "customers" VALUES(1,'Agarwal General Store','Agarwal Ji','12 Sadar Bazaar','','Meerut','Uttar Pradesh','250001','00TEST0000A1Z1','9000000001',NULL,'Test note: prefers delivery before 11 am, pays by cheque every Monday. Ask for the godown key at the back gate.');
INSERT INTO "customers" VALUES(2,'Bansal Kirana Store','Bansal','4 Station Road','','Agra','Uttar Pradesh','282001','00TEST0000A1Z2','9000000002',NULL,'');
INSERT INTO "customers" VALUES(3,'Chaudhary Provisions','','88 Civil Lines','','Lucknow','Uttar Pradesh','226001','00TEST0000A1Z3','9000000003',10,'');
INSERT INTO "customers" VALUES(4,'Dixit Super Mart','Dixit','2 Mall Road','','Kanpur','Uttar Pradesh','208001','','9000000004',7,'');
INSERT INTO "customers" VALUES(5,'Saini Stores','Saini Ji','31 Begum Bridge','','Meerut','Uttar Pradesh','250002','00TEST0000A1Z5','9000000005',NULL,'');
CREATE TABLE items (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			company_id  INTEGER NOT NULL,
			name        TEXT NOT NULL,
			pack_size   REAL NOT NULL DEFAULT 0,
			gst_percent REAL NOT NULL DEFAULT 0,
			hsn         INTEGER NOT NULL DEFAULT 0, tax_name TEXT NOT NULL DEFAULT '', markup_percent REAL,
			UNIQUE (company_id, name, pack_size),
			FOREIGN KEY (company_id) REFERENCES companies(id)
		);
INSERT INTO "items" VALUES(1,1,'Masala Peanuts 200g',40.0,12.0,2008,'',NULL);
INSERT INTO "items" VALUES(2,1,'Roasted Chana 500g',20.0,5.0,2008,'',0.0);
INSERT INTO "items" VALUES(3,1,'Salted Cashew 100g',50.0,12.0,2008,'',NULL);
INSERT INTO "items" VALUES(4,2,'Glucose Biscuit 75g',120.0,18.0,1905,'',NULL);
INSERT INTO "items" VALUES(5,2,'Cream Biscuit 150g',60.0,18.0,1905,'',8.0);
INSERT INTO "items" VALUES(6,2,'Rusk 300g',24.0,5.0,1905,'',NULL);
INSERT INTO "items" VALUES(7,3,'Aloo Bhujia 400g',30.0,12.0,2106,'',NULL);
INSERT INTO "items" VALUES(8,3,'Moong Dal 200g',48.0,12.0,2106,'',NULL);
INSERT INTO "items" VALUES(9,3,'Khatta Meetha 1kg',12.0,12.0,2106,'',NULL);
INSERT INTO "items" VALUES(10,4,'Orange Candy Jar',6.0,18.0,1704,'',NULL);
INSERT INTO "items" VALUES(11,4,'Mango Toffee Pouch',36.0,18.0,1704,'',NULL);
INSERT INTO "items" VALUES(12,5,'Instant Noodles 70g',96.0,12.0,1902,'',NULL);
INSERT INTO "items" VALUES(13,5,'Tomato Ketchup 1kg',12.0,12.0,2103,'',NULL);
CREATE TABLE purchase_bill_items (
			id        INTEGER PRIMARY KEY AUTOINCREMENT,
			bill_id   INTEGER NOT NULL,
			item_id   INTEGER NOT NULL,
			tax_qty   REAL NOT NULL DEFAULT 0,
			tax_value REAL NOT NULL DEFAULT 0,
			d_qty     REAL NOT NULL DEFAULT 0,
			d_value   REAL NOT NULL DEFAULT 0,
			discount  REAL NOT NULL DEFAULT 0,
			remarks   TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (bill_id) REFERENCES purchase_bills(id) ON DELETE CASCADE,
			FOREIGN KEY (item_id) REFERENCES items(id)
		);
INSERT INTO "purchase_bill_items" VALUES(1,1,1,50.0,12000.0,2.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(2,1,2,30.0,9000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(3,2,4,40.0,24000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(4,2,6,25.0,6000.0,1.0,240.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(5,3,7,40.0,26400.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(6,3,8,20.0,9600.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(7,4,10,60.0,10800.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(8,4,11,30.0,10800.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(9,5,12,50.0,33600.0,2.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(10,5,13,40.0,48000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(11,6,3,25.0,15000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(12,6,1,40.0,9600.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(13,7,5,50.0,21000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(14,7,4,30.0,18000.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(15,8,9,20.0,4800.0,0.0,0.0,0.0,'');
INSERT INTO "purchase_bill_items" VALUES(16,8,7,25.0,16500.0,1.0,0.0,0.0,'');
CREATE TABLE purchase_bills (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			company_id  INTEGER NOT NULL,
			bill_number TEXT NOT NULL,
			date        TEXT NOT NULL,
			FOREIGN KEY (company_id) REFERENCES companies(id)
		);
INSERT INTO "purchase_bills" VALUES(1,1,'ST/26-27/101','12-Jul-26');
INSERT INTO "purchase_bills" VALUES(2,2,'GF-2026-0411','17-Jul-26');
INSERT INTO "purchase_bills" VALUES(3,3,'MS/0789','27-Jul-26');
INSERT INTO "purchase_bills" VALUES(4,4,'VC-1120','01-Aug-26');
INSERT INTO "purchase_bills" VALUES(5,5,'KA/26-27/55','16-Aug-26');
INSERT INTO "purchase_bills" VALUES(6,1,'ST/26-27/140','31-Aug-26');
INSERT INTO "purchase_bills" VALUES(7,2,'GF-2026-0502','15-Sep-26');
INSERT INTO "purchase_bills" VALUES(8,3,'MS/0851','01-Oct-26');
CREATE TABLE sales_order_items (
			id       INTEGER PRIMARY KEY AUTOINCREMENT,
			order_id INTEGER NOT NULL,
			item_id  INTEGER NOT NULL,
			rate     REAL NOT NULL DEFAULT 0,
			qty      REAL NOT NULL DEFAULT 0, custom_pack_size REAL NOT NULL DEFAULT 0,
			FOREIGN KEY (order_id) REFERENCES sales_orders(id) ON DELETE CASCADE,
			FOREIGN KEY (item_id) REFERENCES items(id)
		);
INSERT INTO "sales_order_items" VALUES(1,1,1,7.5,10.0,0.0);
INSERT INTO "sales_order_items" VALUES(2,1,4,6.5,8.0,0.0);
INSERT INTO "sales_order_items" VALUES(3,2,7,27.0,6.0,0.0);
INSERT INTO "sales_order_items" VALUES(4,2,10,40.0,12.0,0.0);
INSERT INTO "sales_order_items" VALUES(5,3,12,9.0,10.0,0.0);
INSERT INTO "sales_order_items" VALUES(6,3,6,12.0,6.0,0.0);
INSERT INTO "sales_order_items" VALUES(7,4,2,18.0,8.0,0.0);
INSERT INTO "sales_order_items" VALUES(8,4,8,12.5,5.0,0.0);
INSERT INTO "sales_order_items" VALUES(9,5,5,9.5,10.0,0.0);
INSERT INTO "sales_order_items" VALUES(10,5,13,125.0,12.0,0.0);
INSERT INTO "sales_order_items" VALUES(11,6,3,15.0,5.0,0.0);
INSERT INTO "sales_order_items" VALUES(12,6,11,13.5,6.0,0.0);
INSERT INTO "sales_order_items" VALUES(13,7,4,6.5,10.0,0.0);
INSERT INTO "sales_order_items" VALUES(14,7,7,27.0,4.0,0.0);
INSERT INTO "sales_order_items" VALUES(15,8,9,25.0,5.0,0.0);
INSERT INTO "sales_order_items" VALUES(16,8,1,7.5,6.0,0.0);
INSERT INTO "sales_order_items" VALUES(17,9,12,9.0,6.0,0.0);
INSERT INTO "sales_order_items" VALUES(18,10,5,9.5,4.0,0.0);
INSERT INTO "sales_order_items" VALUES(19,10,6,12.0,4.0,0.0);
CREATE TABLE sales_orders (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			customer_id INTEGER NOT NULL,
			date        TEXT NOT NULL, delivered INTEGER NOT NULL DEFAULT 0, delivery_number INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY (customer_id) REFERENCES customers(id)
		);
INSERT INTO "sales_orders" VALUES(1,1,'22-Jul-26',1,1);
INSERT INTO "sales_orders" VALUES(2,2,'06-Aug-26',1,2);
INSERT INTO "sales_orders" VALUES(3,3,'21-Aug-26',1,3);
INSERT INTO "sales_orders" VALUES(4,5,'05-Sep-26',1,4);
INSERT INTO "sales_orders" VALUES(5,4,'17-Sep-26',1,5);
INSERT INTO "sales_orders" VALUES(6,1,'25-Sep-26',1,6);
INSERT INTO "sales_orders" VALUES(7,3,'03-Oct-26',1,7);
INSERT INTO "sales_orders" VALUES(8,5,'10-Oct-26',0,0);
INSERT INTO "sales_orders" VALUES(9,4,'13-Oct-26',0,0);
INSERT INTO "sales_orders" VALUES(10,1,'15-Oct-26',0,0);
CREATE TABLE schema_migrations (
		id      INTEGER PRIMARY KEY,
		applied TEXT    NOT NULL
	);
INSERT INTO "schema_migrations" VALUES(1,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(2,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(3,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(4,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(5,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(6,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(7,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(8,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(9,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(10,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(11,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(12,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(13,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(14,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(15,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(16,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(17,'2026-12-11 03:32:09');
INSERT INTO "schema_migrations" VALUES(18,'2026-12-11 03:32:09');
COMMIT;
