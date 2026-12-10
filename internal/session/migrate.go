package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
)

// migrateSessionLines rewrites a session below CurrentVersion.
// version 1 (and a missing version, passed as 1) gains ids and a single
// parent chain, and compaction firstKeptEntryIndex becomes firstKeptEntryId.
// The index counts parsed records, including the header at 0.
// Below version 3, message.role hookMessage becomes custom.
// The returned lines are the header followed by the entries.
func migrateSessionLines(version int, headerLine string, entryLines []string) ([]string, error) {
	objs := make([]map[string]json.RawMessage, 0, 1+len(entryLines))
	header, err := jsonObject(headerLine)
	if err != nil {
		return nil, err
	}
	objs = append(objs, header)
	for _, line := range entryLines {
		obj, err := jsonObject(line)
		if err != nil {
			return nil, err
		}
		objs = append(objs, obj)
	}
	if version < 2 {
		assignV1IDs(objs)
		linkV1Compaction(objs)
	}
	if version < 3 {
		if err := renameHookMessages(objs); err != nil {
			return nil, err
		}
	}
	lines := make([]string, len(objs))
	for i, obj := range objs {
		b, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		lines[i] = string(b)
	}
	return lines, nil
}

func assignV1IDs(objs []map[string]json.RawMessage) {
	used := map[string]struct{}{}
	var prev string
	havePrev := false
	for _, obj := range objs {
		if jsonType(obj) == "session" {
			continue
		}
		id := uniqueID(used)
		obj["id"] = rawJSONString(id)
		if !havePrev {
			obj["parentId"] = json.RawMessage("null")
		} else {
			obj["parentId"] = rawJSONString(prev)
		}
		prev = id
		havePrev = true
	}
}

// linkV1Compaction resolves firstKeptEntryIndex after every entry has its new id.
// A numeric index that does not name a non-session entry is removed and leaves
// firstKeptEntryId unset. Non-numeric values are left in place.
func linkV1Compaction(objs []map[string]json.RawMessage) {
	for _, obj := range objs {
		if jsonType(obj) != "compaction" {
			continue
		}
		raw, ok := obj["firstKeptEntryIndex"]
		if !ok {
			continue
		}
		idx, isNumber, usable := entryIndex(raw)
		if !isNumber {
			continue
		}
		delete(obj, "firstKeptEntryIndex")
		if !usable || idx < 0 || idx >= len(objs) {
			continue
		}
		target := objs[idx]
		if jsonType(target) == "session" {
			continue
		}
		id, ok := rawString(target["id"])
		if !ok || id == "" {
			continue
		}
		obj["firstKeptEntryId"] = rawJSONString(id)
	}
}

func renameHookMessages(objs []map[string]json.RawMessage) error {
	for _, obj := range objs {
		switch jsonType(obj) {
		case "session":
			obj["version"] = json.RawMessage(strconv.Itoa(CurrentVersion))
		case "message":
			raw, ok := obj["message"]
			if !ok {
				continue
			}
			var msg map[string]json.RawMessage
			if err := json.Unmarshal(raw, &msg); err != nil || msg == nil {
				continue
			}
			role, ok := rawString(msg["role"])
			if !ok || role != "hookMessage" {
				continue
			}
			msg["role"] = rawJSONString("custom")
			rewritten, err := json.Marshal(msg)
			if err != nil {
				return err
			}
			obj["message"] = rewritten
		}
	}
	return nil
}

func rewriteSessionLines(path string, lines []string) error {
	return writeSessionFile(path, 0o600, false, func(f *os.File) error {
		for _, line := range lines {
			if _, err := io.WriteString(f, line); err != nil {
				return err
			}
			if _, err := f.Write([]byte{'\n'}); err != nil {
				return err
			}
		}
		return nil
	})
}

func decodeSession(headerLine string, entryLines []string) (Header, []Entry, error) {
	var header Header
	if err := json.Unmarshal([]byte(headerLine), &header); err != nil {
		return Header{}, nil, err
	}
	entries := make([]Entry, 0, len(entryLines))
	for _, line := range entryLines {
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return Header{}, nil, err
		}
		entries = append(entries, e)
	}
	return header, entries, nil
}

func jsonObject(line string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("session record is not a JSON object")
	}
	return obj, nil
}

func jsonType(obj map[string]json.RawMessage) string {
	typ, _ := rawString(obj["type"])
	return typ
}

func rawString(raw json.RawMessage) (string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func rawJSONString(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

// entryIndex reports whether raw is a JSON number and, when it is a
// non-negative integer, the index it names.
func entryIndex(raw json.RawMessage) (idx int, isNumber, usable bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false, false
	}
	if math.Trunc(f) != f || f < 0 || f > float64(math.MaxInt) {
		return 0, true, false
	}
	return int(f), true, true
}

func uniqueID(used map[string]struct{}) string {
	for range 100 {
		id := newUUID()
		if _, ok := used[id]; ok {
			continue
		}
		used[id] = struct{}{}
		return id
	}
	id := newUUID()
	used[id] = struct{}{}
	return id
}
