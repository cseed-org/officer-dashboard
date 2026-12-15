package store

import (
	"context"
	"testing"
)

func TestClubPicturesUpgrade(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0061")
	must(`UPDATE club_settings SET website_url='https://example.org', notion_url='https://notion.example'`)
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	s, err := On(db).ClubSettings(context.Background())
	if err != nil || s.WebsiteURL != "https://example.org" || s.NotionURL != "https://notion.example" || s.LinkIcons != (LinkIcons{}) {
		t.Fatalf("%+v %v", s, err)
	}
	if pictures, err := On(db).WelcomePictures(context.Background()); err != nil || len(pictures) != 0 {
		t.Fatal(pictures, err)
	}
	for name, query := range map[string]string{
		"another link":            `INSERT INTO club_link_icons VALUES('other','folder',NULL,NULL,1)`,
		"an upload with no bytes": `INSERT INTO club_link_icons VALUES('drive','upload','image/png',NULL,1)`,
		"a name with bytes":       `INSERT INTO club_link_icons VALUES('drive','folder','image/png',x'00',1)`,
		"another kind of file":    `INSERT INTO club_link_icons VALUES('drive','upload','text/html',x'00',1)`,
		"a picture without words": `INSERT INTO welcome_pictures VALUES('a',1,'','image/jpeg',1,1,x'00',1)`,
	} {
		if _, err := db.Exec(query); err == nil {
			t.Errorf("stored %s", name)
		}
	}
	must(`INSERT INTO club_link_icons VALUES('drive','upload','image/png',x'00',1)`)
	must(`INSERT INTO welcome_pictures VALUES('a',1,'Words','image/jpeg',1,1,x'00',1)`)
}
