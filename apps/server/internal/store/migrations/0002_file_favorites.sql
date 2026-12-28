CREATE TABLE `file_favorites` (
	`user_id` text PRIMARY KEY NOT NULL,
	`items` text NOT NULL,
	FOREIGN KEY (`user_id`) REFERENCES `users`(`id`) ON UPDATE no action ON DELETE cascade
);
