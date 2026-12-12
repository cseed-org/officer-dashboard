-- Pictures the club chooses for itself. Like event covers (0009) they are kept in the database:
-- they are small once the server has resized them, and must work without Drive.
--
-- The icon of a club link: 'upload', with its bytes, or the name of a built-in one
-- (api/club_pictures.go). A link without a row has none and looks as it always did.
CREATE TABLE club_link_icons (
 link TEXT PRIMARY KEY NOT NULL CHECK(link IN ('website','notion','drive')),
 icon TEXT NOT NULL CHECK(length(icon) BETWEEN 1 AND 40),
 mime_type TEXT CHECK(mime_type IN ('image/png','image/svg+xml')),
 bytes BLOB CHECK(length(bytes) BETWEEN 1 AND 524288),
 updated_at INTEGER NOT NULL,
 CHECK((icon = 'upload') = (bytes IS NOT NULL) AND (icon = 'upload') = (mime_type IS NOT NULL))
);
--> statement-breakpoint
-- The pictures behind the words on the hello screen, in the order of position.
CREATE TABLE welcome_pictures (
 id TEXT PRIMARY KEY NOT NULL,
 position INTEGER NOT NULL,
 alt TEXT NOT NULL CHECK(length(alt) BETWEEN 1 AND 200),
 mime_type TEXT NOT NULL CHECK(mime_type = 'image/jpeg'),
 width INTEGER NOT NULL CHECK(width > 0),
 height INTEGER NOT NULL CHECK(height > 0),
 bytes BLOB NOT NULL CHECK(length(bytes) BETWEEN 1 AND 5242880),
 created_at INTEGER NOT NULL
);
