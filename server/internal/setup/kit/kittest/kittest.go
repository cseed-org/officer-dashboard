// Package kittest holds the cases the recovery kit's tests share across packages: the
// ways an admin may save the private key, and the ways backup.env may spell a recipient
// (reviews F-1 and F-2 of #133). Only tests import it.
package kittest

import (
	"strings"
	"testing"
)

// SavedShape is one way an admin may save the key the kit shows: the saved file's content,
// whether `age -d -i` reads that file, and the words the kit's refusal must use.
type SavedShape struct {
	Name, File string
	AgeOK      bool
	Why        string
}

// SavedShapes are the reviewer's seven shapes, for the private key private.
func SavedShapes(private string) []SavedShape {
	data := []byte(private)
	i := len("AGE-SECRET-KEY-1") + 10
	if data[i] == 'Q' {
		data[i] = 'P'
	} else {
		data[i] = 'Q'
	}
	return []SavedShape{
		{"flush left", private + "\n", true, ""},
		{"indented as a copied display line", "  " + private + "\n", false, "starts with spaces"},
		{"trailing space", private + " \n", false, "ends with spaces"},
		{"lower case", strings.ToLower(private) + "\n", false, "capital letters"},
		{"data part only", private[len("AGE-SECRET-KEY-"):] + "\n", false, "only part of the key"},
		{"wrapped at column 60", private[:60] + "\n" + private[60:] + "\n", false, "cut short (60 of 74"},
		{"one wrong character", string(data) + "\n", false, "a character is wrong"},
	}
}

// FirstLine is what a hidden read of the pasted file gives back: its first line.
func FirstLine(file string) string {
	line, _, _ := strings.Cut(file, "\n")
	return line
}

// AssertNoKeyPart fails when s holds any 8 consecutive characters of the key's secret part.
func AssertNoKeyPart(t *testing.T, s, private string) {
	t.Helper()
	data := strings.TrimPrefix(private, "AGE-SECRET-KEY-1")
	for _, form := range []string{data, strings.ToLower(data)} {
		for i := 0; i+8 <= len(form); i++ {
			if strings.Contains(s, form[i:i+8]) {
				t.Fatalf("%q holds part of the key", s)
			}
		}
	}
}

// RecipientSpelling is one way backup.env may spell BACKUP_AGE_RECIPIENT. Set means the
// real recipient is in effect; Lines, when set, are where a reader must refuse instead.
// ExampleToo means the deploy directory's backup.env.example holds the real value too.
type RecipientSpelling struct {
	Name, Env  string
	Set        bool
	Lines      []int
	ExampleToo bool
}

// Unset reports whether the spelling leaves no recipient and nothing to refuse.
func (c RecipientSpelling) Unset() bool { return !c.Set && c.Lines == nil }

// RecipientSpellings are the reviewer's thirteen spellings and a few more, with real
// standing for an existing recipient.
func RecipientSpellings(real string) []RecipientSpelling {
	return []RecipientSpelling{
		{Name: "plain", Env: "A=1\nBACKUP_AGE_RECIPIENT=" + real + "\n", Set: true},
		{Name: "double quotes", Env: "BACKUP_AGE_RECIPIENT=\"" + real + "\"\n", Set: true},
		{Name: "spaces", Env: "  BACKUP_AGE_RECIPIENT = " + real + "  \n", Set: true},
		{Name: "export", Env: "export BACKUP_AGE_RECIPIENT=" + real + "\n", Set: true},
		{Name: "crlf", Env: "A=1\r\nBACKUP_AGE_RECIPIENT=" + real + "\r\n", Set: true},
		{Name: "comment after", Env: "BACKUP_AGE_RECIPIENT=" + real + " # club key\n", Set: true},
		{Name: "bom first line", Env: "\uFEFFBACKUP_AGE_RECIPIENT=" + real + "\nA=1\n", Set: true},
		{Name: "example edited", Env: "BACKUP_AGE_RECIPIENT=" + real + "\n", Set: true, ExampleToo: true},
		{Name: "yaml colon", Env: "A=1\nBACKUP_AGE_RECIPIENT: " + real + "\n", Lines: []int{2}},
		{Name: "commented real", Env: "#BACKUP_AGE_RECIPIENT=" + real + "\nBACKUP_AGE_RECIPIENT=age1...\n", Lines: []int{1}},
		{Name: "lower-case key", Env: "backup_age_recipient=" + real + "\n", Lines: []int{1}},
		{Name: "twice real then example", Env: "BACKUP_AGE_RECIPIENT=" + real + "\nBACKUP_AGE_RECIPIENT=age1...\n", Lines: []int{1, 2}},
		{Name: "twice real then empty", Env: "BACKUP_AGE_RECIPIENT=" + real + "\nBACKUP_AGE_RECIPIENT=\n", Lines: []int{1, 2}},
		{Name: "empty", Env: "BACKUP_AGE_RECIPIENT=\n"},
		{Name: "placeholder", Env: "BACKUP_AGE_RECIPIENT=age1...\n"},
		{Name: "placeholder with an edited example", Env: "BACKUP_AGE_RECIPIENT=age1...\n", ExampleToo: true},
		{Name: "commented placeholder", Env: "#BACKUP_AGE_RECIPIENT=age1...\nBACKUP_AGE_RECIPIENT=\n"},
		{Name: "mentioned in prose", Env: "# BACKUP_AGE_RECIPIENT is set by scripts/setup kit\nBACKUP_AGE_RECIPIENT=age1...\n"},
		// Review N2-4 of #133: prose with a separator after the name holds no recipient.
		{Name: "prose with a colon", Env: "# BACKUP_AGE_RECIPIENT: set by scripts/setup kit\nBACKUP_AGE_RECIPIENT=age1...\n"},
		{Name: "prose with an example value", Env: "# BACKUP_AGE_RECIPIENT=<your age1 recipient>\nBACKUP_AGE_RECIPIENT=age1...\n"},
		// A commented recipient is still refused in capitals and inside prose.
		{Name: "commented real in capitals", Env: "# BACKUP_AGE_RECIPIENT=" + strings.ToUpper(real) + "\nBACKUP_AGE_RECIPIENT=age1...\n", Lines: []int{1}},
		{Name: "commented real after prose", Env: "# BACKUP_AGE_RECIPIENT: was " + real + " until May\nBACKUP_AGE_RECIPIENT=age1...\n", Lines: []int{1}},
		// Review N2-3 of #133: a byte order mark before the placeholder line. Reader and
		// writer both drop it, so the line is written in place and no second one appears.
		{Name: "bom before the placeholder", Env: "\uFEFFBACKUP_AGE_RECIPIENT=age1...\nA=1\n"},
	}
}
