package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

type Memo struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Body      string    `json:"body"`
}

const memoEnd = "\n\n---\n\n"

var memoHeader = regexp.MustCompile(`(?m)^<!-- memo: ([0-9a-f-]{36}) \| ([0-9]{2}:[0-9]{2}:[0-9]{2}) -->\n`)
var escapedHeader = regexp.MustCompile(`(?m)^\\*<!-- memo: `)
var inlineTag = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_#/])#[\p{L}\p{N}_-]+`)

func ValidateID(id string) error {
	value, err := uuid.Parse(id)
	if err != nil || value.Version() != 7 || value.Variant() != uuid.RFC4122 || value.String() != id {
		return fmt.Errorf("%w: expected a canonical UUIDv7", ErrInvalid)
	}
	return nil
}

func ValidateMemo(memo Memo) error {
	if err := ValidateID(memo.ID); err != nil {
		return err
	}
	if memo.CreatedAt.IsZero() || memo.CreatedAt.Year() < 1970 || memo.CreatedAt.Year() > 9999 {
		return fmt.Errorf("%w: invalid memo timestamp", ErrInvalid)
	}
	if strings.TrimSpace(memo.Body) == "" || len(memo.Body) > MaxMarkdown ||
		!utf8.ValidString(memo.Body) || strings.ContainsRune(memo.Body, 0) {
		return fmt.Errorf("%w: expected nonempty UTF-8 memo up to 2 MiB", ErrInvalid)
	}
	return nil
}

func (v *Vault) Memos() ([]Memo, error) {
	result := make([]Memo, 0)
	entries, err := fs.ReadDir(v.root.FS(), "memos")
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		date := strings.TrimSuffix(entry.Name(), ".md")
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			continue
		}
		name := path.Join("memos", entry.Name())
		if err := v.noSymlinks(name); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		data, err := v.root.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, memo := range parseMemos(date, string(data), v.Location) {
			if !seen[memo.ID] {
				result = append(result, memo)
				seen[memo.ID] = true
			}
		}
	}
	slices.SortFunc(result, func(a, b Memo) int { return strings.Compare(b.ID, a.ID) })
	return result, nil
}

func parseMemos(date, data string, location *time.Location) []Memo {
	data = strings.ReplaceAll(data, "\r\n", "\n")
	matches := memoHeader.FindAllStringSubmatchIndex(data, -1)
	memos := make([]Memo, 0, len(matches))
	for i, match := range matches {
		id := data[match[2]:match[3]]
		if ValidateID(id) != nil {
			continue
		}
		clock := data[match[4]:match[5]]
		localTime, err := time.ParseInLocation(time.DateOnly+" "+time.TimeOnly, date+" "+clock, location)
		if err != nil {
			continue
		}
		// A matching UUID timestamp recovers milliseconds and distinguishes repeated DST hours.
		secs, nanos := uuid.MustParse(id).Time().UnixTime()
		uuidTime := time.Unix(secs, nanos)
		if uuidTime.In(location).Format(time.DateOnly+" "+time.TimeOnly) == date+" "+clock {
			localTime = uuidTime
		}
		end := len(data)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := data[match[1]:end]
		if strings.HasSuffix(body, memoEnd) {
			body = strings.TrimSuffix(body, memoEnd)
		} else {
			body = strings.TrimSuffix(body, "\n\n---\n")
		}
		body = escapedHeader.ReplaceAllStringFunc(body, func(header string) string {
			return strings.TrimPrefix(header, "\\")
		})
		memos = append(memos, Memo{ID: id, CreatedAt: localTime.UTC(), Body: body})
	}
	return memos
}

func (v *Vault) AppendMemo(memo Memo) error {
	if err := ValidateMemo(memo); err != nil {
		return err
	}
	localTime := memo.CreatedAt.In(v.Location)
	date := localTime.Format(time.DateOnly)
	if len(date) != len(time.DateOnly) {
		return fmt.Errorf("%w: timestamp is outside vault calendar", ErrInvalid)
	}
	name := "memos/" + date + ".md"
	if err := v.noSymlinks(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := v.root.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	prefix := string(data)
	if prefix != "" && !strings.HasSuffix(prefix, "\n\n") {
		prefix += "\n"
		if !strings.HasSuffix(prefix, "\n\n") {
			prefix += "\n"
		}
	}
	body := escapedHeader.ReplaceAllStringFunc(strings.ReplaceAll(memo.Body, "\r\n", "\n"), func(header string) string {
		return "\\" + header
	})
	record := fmt.Sprintf("<!-- memo: %s | %s -->\n%s%s", memo.ID, localTime.Format(time.TimeOnly), body, memoEnd)
	return v.atomicWrite(name, strings.NewReader(prefix+record))
}

func Tags(content string, frontmatter bool) []string {
	tags := make([]string, 0)
	if frontmatter {
		lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
		if end := slices.Index(lines[1:], "---") + 1; lines[0] == "---" && end > 0 {
			var doc struct {
				Tags []string `yaml:"tags"`
			}
			if yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &doc) == nil {
				tags = append(tags, doc.Tags...)
			}
			content = strings.Join(lines[end+1:], "\n")
		}
	}
	for _, match := range inlineTag.FindAllString(content, -1) {
		_, tag, _ := strings.Cut(match, "#")
		tags = append(tags, tag)
	}
	for i, tag := range tags {
		tags[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	}
	tags = slices.DeleteFunc(tags, func(tag string) bool { return tag == "" })
	slices.Sort(tags)
	return slices.Compact(tags)
}
