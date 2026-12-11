package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"chlovoid/server/internal/storage"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Index struct {
	db    *sql.DB
	epoch string
}

const schema = `
CREATE TABLE IF NOT EXISTS clock (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  epoch TEXT NOT NULL,
  revision INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS entries (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  key TEXT NOT NULL,
  revision INTEGER NOT NULL UNIQUE,
  payload TEXT,
  tags TEXT NOT NULL DEFAULT '[]',
  UNIQUE(kind, key)
);
CREATE TABLE IF NOT EXISTS receipts (id TEXT PRIMARY KEY, request TEXT NOT NULL, result TEXT NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS search_text USING fts5(title, body, tags, tokenize='unicode61');
CREATE VIRTUAL TABLE IF NOT EXISTS search_trigram USING fts5(title, body, tags, tokenize='trigram');
`

func Open(filename string) (*Index, error) {
	db, err := sql.Open("sqlite", filename)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec("INSERT OR IGNORE INTO clock(singleton, epoch) VALUES (1, ?)", uuid.NewString()); err != nil {
		db.Close()
		return nil, err
	}
	var epoch string
	if err := db.QueryRow("SELECT epoch FROM clock").Scan(&epoch); err != nil {
		db.Close()
		return nil, err
	}
	return &Index{db: db, epoch: epoch}, nil
}

func (i *Index) Close() error { return i.db.Close() }

type entry struct {
	kind    string
	key     string
	title   string
	body    string
	tags    []string
	payload any
}

func (i *Index) Reconcile(vault *storage.Vault) error {
	notes, err := vault.Notes()
	if err != nil {
		return err
	}
	memos, err := vault.Memos()
	if err != nil {
		return err
	}
	tx, err := i.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seen := make(map[[2]string]bool, len(notes)+len(memos))
	for _, note := range notes {
		item := entry{"note", note.Path, note.Path, note.Content, storage.Tags(note.Content, strings.HasPrefix(note.Path, "blog/")), note}
		if err := update(tx, item); err != nil {
			return err
		}
		seen[[2]string{item.kind, item.key}] = true
	}
	for _, memo := range memos {
		item := entry{"memo", memo.ID, "", memo.Body, storage.Tags(memo.Body, false), memo}
		if err := update(tx, item); err != nil {
			return err
		}
		seen[[2]string{item.kind, item.key}] = true
	}
	rows, err := tx.Query("SELECT kind, key FROM entries WHERE payload IS NOT NULL ORDER BY key")
	if err != nil {
		return err
	}
	var deleted []entry
	for rows.Next() {
		var item entry
		if err := rows.Scan(&item.kind, &item.key); err != nil {
			rows.Close()
			return err
		}
		if !seen[[2]string{item.kind, item.key}] {
			deleted = append(deleted, item)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range deleted {
		if err := update(tx, item); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func update(tx *sql.Tx, item entry) error {
	var payload sql.NullString
	if item.payload != nil {
		data, err := json.Marshal(item.payload)
		if err != nil {
			return err
		}
		payload = sql.NullString{String: string(data), Valid: true}
	}
	var previous sql.NullString
	err := tx.QueryRow("SELECT payload FROM entries WHERE kind=? AND key=?", item.kind, item.key).Scan(&previous)
	if err == nil && previous == payload {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var revision, rowid int64
	if err := tx.QueryRow("UPDATE clock SET revision=revision+1 RETURNING revision").Scan(&revision); err != nil {
		return err
	}
	tags, err := json.Marshal(item.tags)
	if err != nil {
		return err
	}
	err = tx.QueryRow(`
INSERT INTO entries(kind,key,revision,payload,tags) VALUES(?,?,?,?,?)
ON CONFLICT(kind,key) DO UPDATE SET revision=excluded.revision,payload=excluded.payload,tags=excluded.tags
RETURNING id`, item.kind, item.key, revision, payload, string(tags)).Scan(&rowid)
	if err != nil {
		return err
	}
	for _, table := range []string{"search_text", "search_trigram"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE rowid=?", rowid); err != nil {
			return err
		}
		if payload.Valid {
			if _, err := tx.Exec("INSERT INTO "+table+"(rowid,title,body,tags) VALUES(?,?,?,?)",
				rowid, item.title, item.body, strings.Join(item.tags, " ")); err != nil {
				return err
			}
		}
	}
	return nil
}

func (i *Index) Memo(id string) (storage.Memo, error) {
	var memo storage.Memo
	var data []byte
	err := i.db.QueryRow("SELECT payload FROM entries WHERE kind='memo' AND key=? AND payload IS NOT NULL", id).Scan(&data)
	if err != nil {
		return memo, err
	}
	err = json.Unmarshal(data, &memo)
	return memo, err
}

func (i *Index) Memos(cursor, tag string, limit int) ([]storage.Memo, error) {
	rows, err := i.db.Query(`
SELECT payload FROM entries
WHERE kind='memo' AND payload IS NOT NULL AND (?='' OR key<?)
AND (?='' OR EXISTS (SELECT 1 FROM json_each(entries.tags) WHERE value=?))
ORDER BY key DESC LIMIT ?`, cursor, cursor, tag, tag, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	memos := make([]storage.Memo, 0)
	for rows.Next() {
		var data []byte
		var memo storage.Memo
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &memo); err != nil {
			return nil, err
		}
		memos = append(memos, memo)
	}
	return memos, rows.Err()
}

type Hit struct {
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Snippet string `json:"snippet"`
}

func (i *Index) Search(query, tag string, limit int) ([]Hit, error) {
	terms := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_'
	})
	querySQL := `SELECT e.kind,e.key,COALESCE(NULLIF(substr(json_extract(e.payload,'$.content'),1,200),''),
substr(json_extract(e.payload,'$.body'),1,200),'') FROM entries e WHERE payload IS NOT NULL`
	var args []any
	if len(terms) > 0 {
		for _, term := range terms {
			phrase := `"` + term + `"`
			if strings.ContainsFunc(term, func(r rune) bool {
				return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
			}) {
				querySQL += ` AND (id IN (SELECT rowid FROM search_trigram WHERE search_trigram MATCH ?)
OR instr(LOWER(payload),LOWER(?))>0 OR instr(LOWER(tags),LOWER(?))>0)`
				args = append(args, phrase, term, term)
			} else {
				querySQL += ` AND id IN (SELECT rowid FROM search_text WHERE search_text MATCH ?)`
				args = append(args, phrase+"*")
			}
		}
	} else if strings.TrimSpace(query) != "" {
		querySQL += " AND instr(payload,?)>0"
		args = append(args, query)
	}
	querySQL += " AND (?='' OR EXISTS(SELECT 1 FROM json_each(e.tags) WHERE value=?)) ORDER BY revision DESC LIMIT ?"
	args = append(args, tag, tag, limit)
	rows, err := i.db.Query(querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := make([]Hit, 0)
	for rows.Next() {
		var hit Hit
		if err := rows.Scan(&hit.Kind, &hit.Key, &hit.Snippet); err != nil {
			return nil, err
		}
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}

type Change struct {
	Kind  string          `json:"kind"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

type Page struct {
	Changes []Change `json:"changes"`
	Cursor  string   `json:"cursor"`
	HasMore bool     `json:"has_more"`
	Reset   bool     `json:"reset"`
}

func (i *Index) Changes(cursor string, limit int) (Page, error) {
	page := Page{Changes: make([]Change, 0)}
	var latest int64
	if err := i.db.QueryRow("SELECT revision FROM clock").Scan(&latest); err != nil {
		return page, err
	}
	var revision int64
	if cursor != "" {
		epoch, offset, ok := strings.Cut(cursor, ":")
		number, err := strconv.ParseInt(offset, 10, 64)
		if !ok || err != nil || number < 0 {
			return page, fmt.Errorf("%w: invalid sync cursor", storage.ErrInvalid)
		}
		if epoch == i.epoch && number <= latest {
			revision = number
		} else {
			page.Reset = true
		}
	}
	rows, err := i.db.Query("SELECT kind,key,payload,revision FROM entries WHERE revision>? ORDER BY revision LIMIT ?",
		revision, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var change Change
		var value sql.NullString
		var offset int64
		if err := rows.Scan(&change.Kind, &change.Key, &value, &offset); err != nil {
			return page, err
		}
		if len(page.Changes) == limit {
			page.HasMore = true
			break
		}
		if value.Valid {
			change.Value = json.RawMessage(value.String)
		}
		page.Changes = append(page.Changes, change)
		revision = offset
	}
	if !page.HasMore {
		revision = latest
	}
	page.Cursor = i.epoch + ":" + strconv.FormatInt(revision, 10)
	return page, rows.Err()
}

func (i *Index) Receipt(id, request string) (json.RawMessage, error) {
	var previous string
	var result json.RawMessage
	var data []byte
	err := i.db.QueryRow("SELECT request,result FROM receipts WHERE id=?", id).Scan(&previous, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && previous != request {
		return nil, fmt.Errorf("%w: operation ID already used for another request", storage.ErrInvalid)
	}
	result = data
	return result, err
}

func (i *Index) SaveReceipt(id, request string, result any) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = i.db.Exec("INSERT INTO receipts(id,request,result) VALUES(?,?,?)", id, request, string(data))
	return err
}

func NormalizeTag(tag string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
}
