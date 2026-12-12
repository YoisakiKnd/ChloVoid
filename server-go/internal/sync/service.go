package sync

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"chlovoid/server/internal/index"
	"chlovoid/server/internal/storage"
	"github.com/google/uuid"
)

type Operation struct {
	ID         string        `json:"id"`
	Kind       string        `json:"kind"`
	Memo       *storage.Memo `json:"memo,omitempty"`
	Path       string        `json:"path,omitempty"`
	Content    *string       `json:"content,omitempty"`
	BaseSHA256 string        `json:"base_sha256,omitempty"`
}

type Result struct {
	ID           string        `json:"id"`
	Status       string        `json:"status"`
	Note         *storage.Note `json:"note,omitempty"`
	Memo         *storage.Memo `json:"memo,omitempty"`
	ConflictPath string        `json:"conflict_path,omitempty"`
	Message      string        `json:"message,omitempty"`
}

type Request struct {
	Cursor     string      `json:"cursor"`
	Operations []Operation `json:"operations"`
}

type Response struct {
	index.Page
	Results []Result `json:"results"`
}

type Service struct {
	Vault *storage.Vault
	Index *index.Index
}

// Call mutations and index reconciliation under the same mutex.
func (s Service) Note(op Operation) (Result, error) {
	r, err := s.writeNote(op)
	if err != nil {
		return r, err
	}
	return r, s.Index.Update(s.Vault, op.Path, r.ConflictPath)
}
func (s Service) writeNote(op Operation) (Result, error) {
	result := Result{ID: op.ID, Status: "ok"}
	if err := storage.ValidateNotePath(op.Path); err != nil {
		return result, err
	}
	if err := storage.ValidateHash(op.BaseSHA256); err != nil {
		return result, err
	}
	current, err := s.Vault.ReadNote(op.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return result, err
	}
	if op.Kind == "delete_note" {
		if current.SHA256 == "" {
			return result, nil
		}
		if current.SHA256 != op.BaseSHA256 {
			result.Status = "conflict"
			result.Note = &current
			return result, nil
		}
		if err := s.Vault.Snapshot(current, true); err != nil {
			return result, err
		}
		return result, s.Vault.DeleteNote(op.Path)
	}
	if op.Content == nil {
		return result, fmt.Errorf("%w: content is required", storage.ErrInvalid)
	}
	if err := storage.ValidateContent(op.Path, *op.Content); err != nil {
		return result, err
	}
	if current.SHA256 == storage.Digest(*op.Content) {
		result.Note = &current
		return result, nil
	}
	if current.SHA256 == op.BaseSHA256 {
		if err := s.Vault.Snapshot(current, false); err != nil {
			return result, err
		}
		note, err := s.Vault.WriteNote(op.Path, *op.Content)
		result.Note = &note
		return result, err
	}
	id := uuid.MustParse(op.ID)
	stamp := id.Time()
	secs, nanos := stamp.UnixTime()
	date := time.Unix(secs, nanos).UTC().Format("20060102T150405Z")
	stem := strings.TrimSuffix(path.Base(op.Path), ".md")
	for len(stem) > 150 {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	conflict := path.Join(path.Dir(op.Path), stem+".conflict-"+date+"-"+op.ID+".md")
	result.Status = "conflict"
	result.ConflictPath = conflict
	if current.SHA256 != "" {
		result.Note = &current
	}
	existing, err := s.Vault.ReadNote(conflict)
	if err == nil {
		if existing.SHA256 != storage.Digest(*op.Content) {
			return result, fmt.Errorf("%w: conflict copy already exists with different content", storage.ErrInvalid)
		}
		return result, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return result, err
	}
	_, err = s.Vault.WriteNote(conflict, *op.Content)
	return result, err
}

func (s Service) Memo(memo storage.Memo, pending map[string]storage.Memo) (storage.Memo, error) {
	if err := storage.ValidateMemo(memo); err != nil {
		return storage.Memo{}, err
	}
	if existing, ok := pending[memo.ID]; ok {
		return existing, nil
	}
	day := "memos/" + memo.CreatedAt.In(s.Vault.Location).Format(time.DateOnly) + ".md"
	if err := s.Index.CheckDay(s.Vault, day); err != nil {
		return storage.Memo{}, err
	}
	existing, err := s.Index.Memo(memo.ID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return storage.Memo{}, err
	}
	if err := s.Vault.AppendMemo(memo); err != nil {
		return storage.Memo{}, err
	}
	memo.Body = strings.ReplaceAll(memo.Body, "\r\n", "\n")
	seconds, nanos := uuid.MustParse(memo.ID).Time().UnixTime()
	if candidate := time.Unix(seconds, nanos); candidate.In(s.Vault.Location).Truncate(time.Second).Equal(memo.CreatedAt.Truncate(time.Second)) {
		memo.CreatedAt = candidate.UTC()
	} else {
		memo.CreatedAt = memo.CreatedAt.UTC().Truncate(time.Second)
	}
	if err := s.Index.Update(s.Vault, day); err != nil {
		return storage.Memo{}, err
	}
	pending[memo.ID] = memo
	return memo, nil
}

func (s Service) Exchange(request Request) (Response, error) {
	response := Response{Results: make([]Result, 0, len(request.Operations))}
	if len(request.Operations) > 50 {
		return response, fmt.Errorf("%w: up to 50 operations per exchange", storage.ErrInvalid)
	}
	if _, err := s.Index.Changes(request.Cursor, 0); err != nil {
		return response, err
	}
	pending := make(map[string]storage.Memo)
	for _, op := range request.Operations {
		result, err := s.apply(op, pending)
		if err != nil {
			return response, err
		}
		response.Results = append(response.Results, result)
	}
	page, err := s.Index.Changes(request.Cursor, 64)
	response.Page = page
	return response, err
}

func (s Service) apply(op Operation, pending map[string]storage.Memo) (Result, error) {
	invalid := func(err error) (Result, error) {
		return Result{ID: op.ID, Status: "invalid", Message: err.Error()}, nil
	}
	if err := storage.ValidateID(op.ID); err != nil {
		return invalid(err)
	}
	request, err := json.Marshal(op)
	if err != nil {
		return Result{}, err
	}
	hash := storage.Digest(string(request))
	receipt, err := s.Index.Receipt(op.ID, hash)
	if errors.Is(err, storage.ErrInvalid) {
		return invalid(err)
	}
	if err != nil {
		return Result{}, err
	}
	if receipt != nil {
		var result Result
		err := json.Unmarshal(receipt, &result)
		return result, err
	}
	result := Result{ID: op.ID, Status: "ok"}
	switch op.Kind {
	case "append_memo":
		if op.Memo == nil {
			return invalid(fmt.Errorf("memo is required"))
		}
		var memo storage.Memo
		memo, err = s.Memo(*op.Memo, pending)
		result.Memo = &memo
	case "put_note", "delete_note":
		result, err = s.Note(op)
	default:
		return invalid(fmt.Errorf("unknown operation kind %q", op.Kind))
	}
	if errors.Is(err, storage.ErrInvalid) {
		return invalid(err)
	}
	if err != nil {
		return result, err
	}
	return result, s.Index.SaveReceipt(op.ID, hash, result)
}
