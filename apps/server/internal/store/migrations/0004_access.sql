CREATE TABLE logins (
	id integer PRIMARY KEY AUTOINCREMENT NOT NULL,
	at integer NOT NULL,
	user_id text,
	username text NOT NULL,
	ip text NOT NULL,
	user_agent text NOT NULL,
	outcome text NOT NULL
);
--> statement-breakpoint
CREATE TABLE trusted_devices (
	id text PRIMARY KEY NOT NULL,
	user_id text NOT NULL,
	expires_at integer NOT NULL,
	FOREIGN KEY (user_id) REFERENCES users(id) ON UPDATE no action ON DELETE cascade
);
