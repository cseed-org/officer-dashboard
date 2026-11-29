package kit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"officerdashboard/internal/setup/hostfiles"
)

// Placeholder is backup.env.example's value for BACKUP_AGE_RECIPIENT. It, and an empty
// value, are the only spellings of "unset". Whatever a backup.env.example found in the
// deploy directory holds is never consulted: an edited template must not turn a real
// recipient into "unset" (review F-2 of #133).
const Placeholder = "age1..."

// UnclearError says that backup.env mentions BACKUP_AGE_RECIPIENT in a way setup cannot
// read as exactly one clean setting. Setup then changes nothing and makes no key.
type UnclearError struct {
	Lines []int // 1-based
	Why   string
}

func (e *UnclearError) Error() string {
	var n []string
	for _, l := range e.Lines {
		n = append(n, fmt.Sprint(l))
	}
	word := "line"
	if len(n) > 1 {
		word = "lines"
	}
	return fmt.Sprintf("backup.env %s %s: %s. Setup never changes or uncomments an existing recipient, and makes no key while this is unclear: fix it by hand, keeping exactly one line BACKUP_AGE_RECIPIENT=<the club's age1… recipient>, or BACKUP_AGE_RECIPIENT=%s if there is none",
		word, strings.Join(n, " and "), e.Why, Placeholder)
}

// mention finds BACKUP_AGE_RECIPIENT followed by = or : (any case, any prefix such as #
// or export), and what comes after the separator.
var mention = regexp.MustCompile(`(?i)BACKUP_AGE_RECIPIENT\s*[=:](.*)$`)

// recipientLike is anything on a commented line that may be a recipient: age1 and at
// least ten letters or digits, in either case, so a mangled or capitalised recipient
// still counts. The placeholder (age1...) and prose such as "<your age1 recipient>" do not.
var recipientLike = regexp.MustCompile(`(?i)age1[0-9a-z]{10,}`)

// ReadRecipient reads BACKUP_AGE_RECIPIENT from dir/backup.env strictly, from its raw
// bytes (a UTF-8 byte order mark is dropped):
//
//   - every line, commented or not, that names the key next to = or : is looked at;
//   - a line Docker Compose and setup both read as one plain setting (hostfiles.ParseEnv,
//     the reader the write path uses) is a setting;
//   - any other such line holding something besides the placeholder or nothing (a
//     commented-out recipient, `KEY: value`, a lower-case key, an unbalanced quote) is
//     unclear, and so is more than one setting line. A commented line is unclear only
//     when it holds something recipient-like (recipientLike); other comments are prose.
//
// It returns the value ("" when unset: empty or the placeholder), or an *UnclearError
// naming the lines. A missing backup.env is an fs.ErrNotExist error.
func ReadRecipient(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "backup.env"))
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return "", fmt.Errorf("backup.env: %w", pe.Err)
		}
		return "", err
	}
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	var settings []int
	value := ""
	var unclear []int
	why := ""
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		m := mention.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if v, ok := hostfiles.ParseEnv([]byte(line)).Get(RecipientKey); ok {
			settings = append(settings, i+1)
			value = strings.TrimSpace(v)
			continue
		}
		if placeholderText(m[1]) {
			continue // a commented-out or stray placeholder holds no recipient
		}
		commented := strings.HasPrefix(strings.TrimSpace(line), "#")
		if commented && !recipientLike.MatchString(m[1]) {
			continue // prose about the setting, such as "# BACKUP_AGE_RECIPIENT: set by setup" (review N2-4 of #133)
		}
		unclear = append(unclear, i+1)
		switch {
		case commented:
			why = "holds a commented-out recipient, which may still be the club's key"
		case why == "":
			why = "mentions BACKUP_AGE_RECIPIENT in a form setup cannot read as one plain KEY=value setting (for example `KEY: value`, a lower-case key or an unbalanced quote)"
		}
	}
	if len(unclear) > 0 {
		return "", &UnclearError{Lines: unclear, Why: why}
	}
	if len(settings) > 1 {
		return "", &UnclearError{Lines: settings, Why: "each set BACKUP_AGE_RECIPIENT; Docker Compose uses only the last one"}
	}
	if value == Placeholder {
		value = ""
	}
	return value, nil
}

// placeholderText reports whether what follows "KEY=" on a line that is not a setting is
// only the placeholder or nothing, ignoring quotes, blanks and a trailing # comment.
func placeholderText(rest string) bool {
	v := strings.TrimSpace(rest)
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	v = strings.Trim(v, `"'`)
	return v == "" || v == Placeholder
}
