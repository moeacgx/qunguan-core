package repeat

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const (
	groupLimit  = 20000
	globalLimit = 500000
	retention   = 24 * time.Hour
)

// 同群一份指纹，记录和指纹分开过期。content 为空的行只为拦截去重，不能参与计时。
const schema = `
PRAGMA auto_vacuum=INCREMENTAL;
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
CREATE TABLE IF NOT EXISTS contents (
 id INTEGER PRIMARY KEY, chat INTEGER NOT NULL, digest BLOB NOT NULL,
 anchors BLOB, size INTEGER NOT NULL, pairs BLOB, UNIQUE(chat,digest)
);
CREATE INDEX IF NOT EXISTS candidates ON contents(chat,anchors,size) WHERE size>0;
CREATE TABLE IF NOT EXISTS posts (
 id INTEGER PRIMARY KEY, chat INTEGER NOT NULL, author INTEGER NOT NULL,
 msg INTEGER NOT NULL, stamp INTEGER NOT NULL, content INTEGER
);
CREATE INDEX IF NOT EXISTS source ON posts(chat,msg);
CREATE INDEX IF NOT EXISTS recent ON posts(content,stamp);
CREATE INDEX IF NOT EXISTS expiry ON posts(stamp);
CREATE INDEX IF NOT EXISTS group_expiry ON posts(chat,stamp);
CREATE INDEX IF NOT EXISTS notices ON posts(chat,author,stamp) WHERE content IS NULL;
CREATE TABLE IF NOT EXISTS counts (chat INTEGER PRIMARY KEY, n INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS added AFTER INSERT ON posts BEGIN
 INSERT INTO counts VALUES(0,1),(new.chat,1) ON CONFLICT(chat) DO UPDATE SET n=n+1;
END;
CREATE TRIGGER IF NOT EXISTS removed AFTER DELETE ON posts BEGIN
 UPDATE counts SET n=n-1 WHERE chat IN (0,old.chat);
 DELETE FROM counts WHERE chat IN (0,old.chat) AND n=0;
 DELETE FROM contents WHERE id=old.content AND NOT EXISTS(SELECT 1 FROM posts WHERE content=old.content);
END;`

type History struct {
	path   string
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

func New(path string) *History { return &History{path: path} }

// 仅在首次启用或有旧记录需要回收时打开文件。单连接保证判定和写入串行。
func (h *History) open(ctx context.Context, create bool) (*sql.DB, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, sql.ErrConnDone
	}
	if h.db != nil {
		return h.db, nil
	}
	if !create {
		if _, err := os.Stat(h.path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	file, err := os.OpenFile(h.path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", h.path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	h.db = db
	return db, nil
}

func (h *History) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.db != nil {
		return h.db.Close()
	}
	return nil
}

func (h *History) Prune(ctx context.Context, now time.Time) error {
	db, err := h.open(ctx, false)
	if err != nil || db == nil {
		return err
	}
	for {
		result, err := db.ExecContext(ctx, `DELETE FROM posts WHERE id IN
		 (SELECT id FROM posts WHERE stamp<=? ORDER BY stamp LIMIT 512)`, now.Add(-retention).Unix())
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if deleted < 512 {
			break
		}
	}
	_, err = db.ExecContext(ctx, "PRAGMA incremental_vacuum(128)")
	return err
}

type Decision struct {
	Rule    model.RepeatRule
	Self    bool
	RetryAt int64
	Notify  bool
	Handled bool
}

// 先保留最新的本人及其他人记录，再分别套用两个时间窗口。只执行一次处罚。
func (d *Decision) match(cfg model.AntiRepeat, own, other, now int64) {
	if cfg.Cross.Enabled && other > 0 {
		until := other + 60*int64(cfg.Cross.IntervalMinutes)
		if until > now {
			d.Rule = cfg.Cross
			d.RetryAt = until
		}
	}
	if cfg.Self.Enabled && own > 0 {
		until := own + 60*int64(cfg.Self.IntervalMinutes)
		if until > now {
			d.Rule = cfg.Self
			d.Self = true
			d.RetryAt = max(d.RetryAt, until)
		}
	}
}

func (h *History) Check(ctx context.Context, m *tg.Message, cfg model.AntiRepeat, now time.Time) (Decision, error) {
	var d Decision
	// 按 Telegram 事件时间计算，避免轮询积压把间隔已满的两条消息算成连续发送。
	stamp := max(m.Date, m.EditDate)
	if stamp <= 0 || stamp > now.Unix() {
		stamp = now.Unix()
	}
	cutoff := now.Add(-retention).Unix()
	if !cfg.Enabled || stamp <= cutoff {
		return d, nil
	}
	f, ok := identify(m, cfg)
	if !ok {
		return d, nil
	}
	db, err := h.open(ctx, true)
	if err != nil {
		return d, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	chat, user, msg := m.Chat.ID, m.From.ID, m.MessageID
	// 重投和未改变内容的编辑不重新计时。编辑成另一条有效广告时仍须检查。
	err = tx.QueryRowContext(ctx, `SELECT content IS NULL FROM posts WHERE chat=? AND msg=? AND stamp>?
	 AND (content IS NULL OR content=(SELECT id FROM contents WHERE chat=? AND digest=?))
	 ORDER BY content IS NULL DESC LIMIT 1`, chat, msg, cutoff, chat, f.digest[:]).Scan(&d.Handled)
	if err == nil {
		return d, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return d, err
	}
	own, other, err := latest(ctx, tx, m, f, cfg, stamp, cutoff)
	if err != nil {
		return d, err
	}
	d.match(cfg, own, other, stamp)
	var content *int64
	if d.RetryAt == 0 {
		var id int64
		err = tx.QueryRowContext(ctx, `INSERT INTO contents(chat,digest,anchors,size,pairs) VALUES(?,?,?,?,?)
		 ON CONFLICT(chat,digest) DO UPDATE SET anchors=excluded.anchors,size=excluded.size,pairs=excluded.pairs
		 RETURNING id`, chat, f.digest[:], f.anchors[:], f.length, f.pairs).Scan(&id)
		if err != nil {
			return d, err
		}
		content = &id
	} else if cfg.Notify || d.Rule.Action == "warn" {
		err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM posts WHERE chat=? AND author=?
		 AND content IS NULL AND stamp>?)`, chat, user, now.Unix()-30).Scan(&d.Notify)
		if err != nil {
			return d, err
		}
	}
	if d.RetryAt != 0 {
		// 拦截回执从实际处理时刻计算提醒冷却，不进入正常发帖计时。
		stamp = now.Unix()
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO posts(chat,author,msg,stamp,content) VALUES(?,?,?,?,?)", chat, user, msg, stamp, content)
	if err != nil {
		return d, err
	}
	if err = capRecords(ctx, tx, chat); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

// 先走完整指纹索引。相似模式仅比较同群、相同关键信息、长度接近的长文。
func latest(ctx context.Context, tx *sql.Tx, m *tg.Message, f fingerprint, cfg model.AntiRepeat, stamp, cutoff int64) (int64, int64, error) {
	chat := m.Chat.ID
	ids := []int64{}
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM contents WHERE chat=? AND digest=?", chat, f.digest[:]).Scan(&id)
	if err == nil {
		ids = append(ids, id)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, err
	}
	if f.length > 0 {
		lower := f.length * cfg.Similarity / (200 - cfg.Similarity)
		upper := f.length * (200 - cfg.Similarity) / cfg.Similarity
		rows, err := tx.QueryContext(ctx, `SELECT id,pairs FROM contents WHERE chat=? AND anchors=? AND size>0
		 AND size BETWEEN ? AND ? AND id<>?`, chat, f.anchors[:], lower, upper, id)
		if err != nil {
			return 0, 0, err
		}
		defer rows.Close()
		for rows.Next() {
			var pairs []byte
			var candidate int64
			if err := rows.Scan(&candidate, &pairs); err != nil {
				return 0, 0, err
			}
			if similar(f.pairs, pairs, cfg.Similarity) {
				ids = append(ids, candidate)
			}
		}
		if err := rows.Err(); err != nil {
			return 0, 0, err
		}
	}
	var own, other int64
	since := max(cutoff, stamp-60*int64(max(cfg.Self.IntervalMinutes, cfg.Cross.IntervalMinutes)))
	for _, id := range ids {
		var selfTime, otherTime int64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(stamp) FILTER(WHERE author=?),0),
		 COALESCE(MAX(stamp) FILTER(WHERE author<>?),0) FROM posts WHERE content=? AND stamp>? AND stamp<=? AND msg<>?`,
			m.From.ID, m.From.ID, id, since, stamp, m.MessageID).Scan(&selfTime, &otherTime)
		if err != nil {
			return 0, 0, err
		}
		own, other = max(own, selfTime), max(other, otherTime)
	}
	return own, other, nil
}

func capRecords(ctx context.Context, tx *sql.Tx, chat int64) error {
	var local, total int
	err := tx.QueryRowContext(ctx, `SELECT n,(SELECT n FROM counts WHERE chat=0) FROM counts WHERE chat=?`, chat).Scan(&local, &total)
	if err != nil {
		return err
	}
	switch {
	case local > groupLimit:
		_, err = tx.ExecContext(ctx, `DELETE FROM posts WHERE id=(SELECT id FROM posts WHERE chat=? ORDER BY stamp,id LIMIT 1)`, chat)
	case total > globalLimit:
		_, err = tx.ExecContext(ctx, `DELETE FROM posts WHERE id=(SELECT id FROM posts ORDER BY stamp,id LIMIT 1)`)
	}
	return err
}
