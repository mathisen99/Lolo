package state

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	v1 "lolo.local/contracts/v1"
)

const memorySchema = `
CREATE TABLE IF NOT EXISTS memory_key(id INTEGER PRIMARY KEY CHECK(id=1), secret BLOB NOT NULL);
INSERT OR IGNORE INTO memory_key VALUES(1, randomblob(32));
CREATE TABLE IF NOT EXISTS memory (
 id INTEGER PRIMARY KEY, network TEXT NOT NULL, room TEXT NOT NULL, msg TEXT NOT NULL, server_id TEXT NOT NULL DEFAULT '',
 at INTEGER NOT NULL, speaker TEXT NOT NULL, nick_key TEXT NOT NULL, person TEXT NOT NULL, body TEXT NOT NULL,
 parent TEXT NOT NULL, addressed TEXT NOT NULL, UNIQUE(network,room,msg));
CREATE INDEX IF NOT EXISTS memory_room ON memory(network,room,at,id);
CREATE INDEX IF NOT EXISTS memory_person ON memory(network,room,person,at);
CREATE INDEX IF NOT EXISTS memory_server ON memory(network,room,server_id) WHERE server_id<>'';
CREATE VIRTUAL TABLE IF NOT EXISTS memory_search USING fts5(body,content='memory',content_rowid='id');
CREATE TRIGGER IF NOT EXISTS memory_insert AFTER INSERT ON memory BEGIN INSERT INTO memory_search(rowid,body) VALUES(new.id,new.body); END;
CREATE TRIGGER IF NOT EXISTS memory_delete AFTER DELETE ON memory BEGIN INSERT INTO memory_search(memory_search,rowid,body) VALUES('delete',old.id,old.body); END;
PRAGMA user_version=3;`

func (s *Store) MemoryPerson(room, mask string) string {
	h := hmac.New(sha256.New, s.memoryKey)
	h.Write([]byte(s.Network + "\x00" + room + "\x00" + mask))
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func (s *Store) Remember(room, nickKey, serverID string, at time.Time, l v1.Line, sources ...string) error {
	const insert = `INSERT INTO memory(network,room,msg,server_id,at,speaker,nick_key,person,body,parent,addressed,recipient_person)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(network,room,msg) DO UPDATE SET server_id=excluded.server_id WHERE excluded.server_id<>''`
	args := []any{s.Network, room, l.MessageID, serverID, at.UnixMilli(), l.Speaker, nickKey, l.Person, l.Text, l.ReplyTo, l.AddressedTo, l.RecipientPerson}
	if len(sources) == 0 || l.Person != "bot" {
		_, err := s.Exec(insert, args...)
		return err
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(insert, args...); err != nil {
		return err
	}
	links, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO answer_sources(memory_id,urls)
 SELECT id,? FROM memory WHERE network=? AND room=? AND msg=? AND person='bot'`, string(links), s.Network, room, l.MessageID); err != nil {
		return err
	}
	return tx.Commit()
}

const memoryFields = "id,at,msg,speaker,person,body,parent,addressed,recipient_person"

type memoryLine struct {
	id, at int64
	line   v1.Line
}

func readMemory(row interface{ Scan(...any) error }) (memoryLine, error) {
	var l memoryLine
	err := row.Scan(&l.id, &l.at, &l.line.MessageID, &l.line.Speaker, &l.line.Person, &l.line.Text, &l.line.ReplyTo, &l.line.AddressedTo, &l.line.RecipientPerson)
	l.line.Time = time.UnixMilli(l.at).UTC().Format(time.RFC3339Nano)
	return l, err
}

func (s *Store) Parent(room, msg string) (v1.Line, bool) {
	return s.findParent(room, msg, "msg")
}
func (s *Store) ServerParent(room, msg string) (v1.Line, bool) {
	return s.findParent(room, msg, "server_id")
}
func (s *Store) findParent(room, msg, column string) (v1.Line, bool) {
	if msg == "" {
		return v1.Line{}, false
	}
	l, err := readMemory(s.QueryRow("SELECT "+memoryFields+" FROM memory WHERE network=? AND room=? AND "+column+"=? AND at>=? ORDER BY id DESC LIMIT 1", s.Network, room, msg, time.Now().AddDate(0, 0, -90).UnixMilli()))
	return l.line, err == nil
}
