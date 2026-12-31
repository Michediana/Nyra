CREATE TABLE metrics (
	at integer PRIMARY KEY NOT NULL,
	cpu real NOT NULL,
	cpu_max real NOT NULL,
	memory real NOT NULL,
	memory_max real NOT NULL,
	load real,
	load_max real,
	disk_read real,
	disk_write real,
	disks text NOT NULL
);
--> statement-breakpoint
CREATE TABLE settings (
	name text PRIMARY KEY NOT NULL,
	value text NOT NULL
);
