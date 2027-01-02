// Package db implements SQLite storage compatible with v2c.db using modernc.org/sqlite (pure Go).
package db

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"github.com/al2m/v2-cli/internal/paths"
)

// SchemaSQL matches the Python v2c.db schema 100%.
const SchemaSQL = `
CREATE TABLE IF NOT EXISTS kv (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscriptions (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT 'v2rayN/7.15',
    hwid TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    upload INTEGER NOT NULL DEFAULT 0,
    download INTEGER NOT NULL DEFAULT 0,
    total INTEGER NOT NULL DEFAULT 0,
    expire INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS servers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    sub_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    pos INTEGER NOT NULL DEFAULT 0,
    remarks TEXT NOT NULL DEFAULT '',
    is_header INTEGER NOT NULL DEFAULT 0,
    protocol TEXT NOT NULL DEFAULT 'vless',
    address TEXT NOT NULL DEFAULT '',
    port INTEGER NOT NULL DEFAULT 0,
    uuid TEXT NOT NULL DEFAULT '',
    encryption TEXT NOT NULL DEFAULT 'none',
    flow TEXT NOT NULL DEFAULT '',
    network TEXT NOT NULL DEFAULT 'tcp',
    security TEXT NOT NULL DEFAULT 'none',
    sni TEXT NOT NULL DEFAULT '',
    alpn TEXT NOT NULL DEFAULT '',
    fp TEXT NOT NULL DEFAULT 'chrome',
    pbk TEXT NOT NULL DEFAULT '',
    sid TEXT NOT NULL DEFAULT '',
    spx TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    host TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT '',
    service_name TEXT NOT NULL DEFAULT '',
    authority TEXT NOT NULL DEFAULT '',
    extra TEXT NOT NULL DEFAULT '',
    allow_insecure INTEGER NOT NULL DEFAULT 0,
    method TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS traffic_stats (
    server_key TEXT PRIMARY KEY,
    remarks TEXT NOT NULL DEFAULT '',
    sub_id TEXT NOT NULL DEFAULT '',
    up_bytes INTEGER NOT NULL DEFAULT 0,
    down_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS app_traffic (
    app_name TEXT PRIMARY KEY,
    up_bytes INTEGER NOT NULL DEFAULT 0,
    down_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bypass_profiles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bypass_exceptions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    profile_id INTEGER NOT NULL REFERENCES bypass_profiles(id) ON DELETE CASCADE,
    pos INTEGER NOT NULL DEFAULT 0,
    name TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL DEFAULT 'direct',
    apps TEXT NOT NULL DEFAULT '',
    targets TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
);
`

var (
	initMu   sync.Mutex
	initDone = make(map[string]struct{})
)

// ResetInitCache forgets the cached initialization state for path (used in tests).
func ResetInitCache(dbPath string) {
	p, err := resolveDB(dbPath)
	if err != nil {
		return
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	initMu.Lock()
	delete(initDone, abs)
	initMu.Unlock()
}

// Server represents a single row in the servers table.
type Server struct {
	Remarks       string `json:"remarks"`
	IsHeader      bool   `json:"is_header"`
	Protocol      string `json:"protocol"`
	Address       string `json:"address"`
	Port          int    `json:"port"`
	UUID          string `json:"uuid"`
	Encryption    string `json:"encryption"`
	Flow          string `json:"flow"`
	Network       string `json:"network"`
	Security      string `json:"security"`
	SNI           string `json:"sni"`
	ALPN          string `json:"alpn"`
	FP            string `json:"fp"`
	PBK           string `json:"pbk"`
	SID           string `json:"sid"`
	SPX           string `json:"spx"`
	Path          string `json:"path"`
	Host          string `json:"host"`
	Mode          string `json:"mode"`
	ServiceName   string `json:"service_name"`
	Authority     string `json:"authority"`
	Extra         string `json:"extra"`
	AllowInsecure bool   `json:"allow_insecure"`
	Method        string `json:"method"`
}

// HWIDSettings stores HWID value and enabled flag.
type HWIDSettings struct {
	HWID    string
	Enabled bool
}

// TrafficStat represents a row in traffic_stats.
type TrafficStat struct {
	ServerKey string
	Remarks   string
	SubID     string
	UpBytes   int64
	DownBytes int64
	UpdatedAt int64
}

// AppTraffic represents a row in app_traffic.
type AppTraffic struct {
	AppName   string
	UpBytes   int64
	DownBytes int64
	UpdatedAt int64
}

// BypassException represents a row in bypass_exceptions.
type BypassException struct {
	ID        int64
	ProfileID int64
	Pos       int
	Name      string
	Action    string
	Apps      string
	Targets   string
	UpdatedAt int64
}

// BypassProfile represents a row in bypass_profiles with its ordered exceptions.
type BypassProfile struct {
	ID         int64
	Name       string
	Mode       string
	SortOrder  int
	UpdatedAt  int64
	Exceptions []BypassException
}

func resolveDB(dbPath string) (string, error) {
	if dbPath != "" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return "", err
		}
		return dbPath, nil
	}
	if err := paths.EnsureDirs(); err != nil {
		return "", err
	}
	return paths.DBFile(), nil
}

func dsn(path string) string {
	const pragmas = "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	p := strings.ReplaceAll(filepath.ToSlash(path), "\\", "/")
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
		p = "/" + p
	}
	if strings.HasPrefix(p, "//") {
		encoded := (&url.URL{Path: p}).EscapedPath()
		return "file://" + encoded + "?" + pragmas
	}
	u := url.URL{
		Scheme:   "file",
		OmitHost: !strings.HasPrefix(p, "/"),
		Path:     p,
		RawQuery: pragmas,
	}
	return u.String()
}

// Open opens a SQLite connection configured with WAL, busy_timeout=10s, and foreign_keys=ON.
func Open(dbPath string) (*sql.DB, error) {
	p, err := resolveDB(dbPath)
	if err != nil {
		return nil, err
	}
	con, err := sql.Open("sqlite", dsn(p))
	if err != nil {
		return nil, err
	}
	con.SetMaxOpenConns(1)
	if _, err := con.Exec("PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;"); err != nil {
		_ = con.Close()
		return nil, err
	}
	return con, nil
}

// WithTx executes fn inside a SQLite transaction on dbPath.
func WithTx(dbPath string, fn func(*sql.Tx) error) error {
	con, err := Open(dbPath)
	if err != nil {
		return err
	}
	defer con.Close()
	tx, err := con.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// InsertServers replaces all servers for subID inside an active transaction.
func InsertServers(tx *sql.Tx, subID string, servers []Server) error {
	if _, err := tx.Exec("DELETE FROM servers WHERE sub_id = ?", subID); err != nil {
		return err
	}
	if len(servers) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO servers (
		sub_id, pos, remarks, is_header, protocol, address, port,
		uuid, encryption, flow, network, security, sni, alpn, fp,
		pbk, sid, spx, path, host, mode, service_name, authority,
		extra, allow_insecure, method
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for pos, s := range servers {
		isHdr := 0
		if s.IsHeader {
			isHdr = 1
		}
		allowIns := 0
		if s.AllowInsecure {
			allowIns = 1
		}
		proto := s.Protocol
		if proto == "" {
			proto = "vless"
		}
		enc := s.Encryption
		if enc == "" {
			enc = "none"
		}
		network := s.Network
		if network == "" {
			network = "tcp"
		}
		sec := s.Security
		if sec == "" {
			sec = "none"
		}
		fp := s.FP
		if fp == "" {
			fp = "chrome"
		}
		if _, err := stmt.Exec(
			subID, pos, s.Remarks, isHdr, proto, s.Address, s.Port,
			s.UUID, enc, s.Flow, network, sec, s.SNI, s.ALPN, fp,
			s.PBK, s.SID, s.SPX, s.Path, s.Host, s.Mode, s.ServiceName, s.Authority,
			s.Extra, allowIns, s.Method,
		); err != nil {
			return err
		}
	}
	return nil
}

// InitDB initializes the schema, seeds default kv & bypass profiles idempotently, and sets mode 0600.
func InitDB(dbPath string) error {
	p, err := resolveDB(dbPath)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if _, err := filepath.EvalSymlinks(abs); err == nil {
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
	}

	initMu.Lock()
	_, cached := initDone[abs]
	initMu.Unlock()
	if cached {
		if _, err := os.Stat(abs); err == nil {
			return nil
		}
	}

	err = WithTx(p, func(tx *sql.Tx) error {
		if _, err := tx.Exec(SchemaSQL); err != nil {
			return err
		}
		for _, kv := range [][2]string{{"mode", "tun"}, {"hwid_enabled", "1"}} {
			if _, err := tx.Exec("INSERT OR IGNORE INTO kv (key, value) VALUES (?, ?)", kv[0], kv[1]); err != nil {
				return err
			}
		}
		var hwid string
		err := tx.QueryRow("SELECT value FROM kv WHERE key='hwid'").Scan(&hwid)
		if err == sql.ErrNoRows || hwid == "" {
			if _, err := tx.Exec("INSERT OR REPLACE INTO kv (key, value) VALUES ('hwid', ?)", uuid.NewString()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		var bpCnt int
		if err := tx.QueryRow("SELECT COUNT(*) FROM bypass_profiles").Scan(&bpCnt); err != nil {
			return err
		}
		if bpCnt == 0 {
			now := time.Now().Unix()
			res, err := tx.Exec(
				"INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
				"allVPN", "tunnel", 0, now,
			)
			if err != nil {
				return err
			}
			vpnID, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := tx.Exec(
				"INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
				"allDIRECT", "direct", 1, now,
			); err != nil {
				return err
			}
			var activeVal string
			err = tx.QueryRow("SELECT value FROM kv WHERE key='active_bypass_profile_id'").Scan(&activeVal)
			if err == sql.ErrNoRows || activeVal == "" {
				if _, err := tx.Exec(
					"INSERT OR REPLACE INTO kv (key, value) VALUES ('active_bypass_profile_id', ?)",
					strconv.FormatInt(vpnID, 10),
				); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	_ = os.Chmod(abs, 0o600)
	initMu.Lock()
	initDone[abs] = struct{}{}
	initMu.Unlock()
	return nil
}

// GetKV fetches a value from kv or returns def if missing.
func GetKV(key, def, dbPath string) (string, error) {
	if err := InitDB(dbPath); err != nil {
		return def, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return def, err
	}
	defer con.Close()
	var val string
	err = con.QueryRow("SELECT value FROM kv WHERE key=?", key).Scan(&val)
	if err == sql.ErrNoRows {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	return val, nil
}

// GetKVLookup fetches a value and indicates whether the key existed.
func GetKVLookup(key, dbPath string) (string, bool, error) {
	if err := InitDB(dbPath); err != nil {
		return "", false, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return "", false, err
	}
	defer con.Close()
	var val string
	err = con.QueryRow("SELECT value FROM kv WHERE key=?", key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetKV stores a key-value pair in kv.
func SetKV(key, value, dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT OR REPLACE INTO kv (key, value) VALUES (?, ?)", key, value)
		return err
	})
}

// GetHWIDSettings returns current HWID value and enabled flag.
func GetHWIDSettings(dbPath string) (HWIDSettings, error) {
	if err := InitDB(dbPath); err != nil {
		return HWIDSettings{Enabled: true}, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return HWIDSettings{Enabled: true}, err
	}
	defer con.Close()
	rows, err := con.Query("SELECT key, value FROM kv WHERE key IN ('hwid','hwid_enabled')")
	if err != nil {
		return HWIDSettings{Enabled: true}, err
	}
	defer rows.Close()
	out := HWIDSettings{Enabled: true}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		switch k {
		case "hwid":
			out.HWID = v
		case "hwid_enabled":
			out.Enabled = v == "1"
		}
	}
	return out, rows.Err()
}

// SetHWID sets the trimmed HWID value.
func SetHWID(val, dbPath string) error {
	return SetKV("hwid", strings.TrimSpace(val), dbPath)
}

// RegenHWID generates a new UUIDv4 HWID and persists it.
func RegenHWID(dbPath string) (string, error) {
	id := uuid.NewString()
	if err := SetKV("hwid", id, dbPath); err != nil {
		return "", err
	}
	return id, nil
}

// ToggleHWID flips hwid_enabled and returns the new boolean value.
func ToggleHWID(dbPath string) (bool, error) {
	cur, err := GetHWIDSettings(dbPath)
	if err != nil {
		return false, err
	}
	next := !cur.Enabled
	val := "0"
	if next {
		val = "1"
	}
	if err := SetKV("hwid_enabled", val, dbPath); err != nil {
		return false, err
	}
	return next, nil
}

// AddTraffic accumulates per-server byte deltas.
func AddTraffic(serverKey, remarks, subID string, upDelta, downDelta int64, dbPath string) error {
	if serverKey == "" {
		return nil
	}
	if upDelta < 0 {
		upDelta = 0
	}
	if downDelta < 0 {
		downDelta = 0
	}
	if upDelta == 0 && downDelta == 0 {
		return nil
	}
	if err := InitDB(dbPath); err != nil {
		return err
	}
	now := time.Now().Unix()
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO traffic_stats (server_key, remarks, sub_id, up_bytes, down_bytes, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(server_key) DO UPDATE SET
				remarks = excluded.remarks,
				sub_id = excluded.sub_id,
				up_bytes = traffic_stats.up_bytes + excluded.up_bytes,
				down_bytes = traffic_stats.down_bytes + excluded.down_bytes,
				updated_at = excluded.updated_at
		`, serverKey, remarks, subID, upDelta, downDelta, now)
		return err
	})
}

// ListTrafficStats returns up to limit server traffic rows sorted by total bytes desc.
func ListTrafficStats(limit int, dbPath string) ([]TrafficStat, error) {
	if limit < 1 {
		limit = 1
	}
	if err := InitDB(dbPath); err != nil {
		return nil, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer con.Close()
	rows, err := con.Query(`
		SELECT server_key, remarks, sub_id, up_bytes, down_bytes, updated_at
		FROM traffic_stats
		ORDER BY (up_bytes + down_bytes) DESC, updated_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrafficStat
	for rows.Next() {
		var s TrafficStat
		if err := rows.Scan(&s.ServerKey, &s.Remarks, &s.SubID, &s.UpBytes, &s.DownBytes, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClearTrafficStats removes all rows from traffic_stats.
func ClearTrafficStats(dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM traffic_stats")
		return err
	})
}

// AddAppTraffic accumulates per-app byte deltas.
func AddAppTraffic(appName string, upDelta, downDelta int64, dbPath string) error {
	if appName == "" {
		return nil
	}
	if upDelta < 0 {
		upDelta = 0
	}
	if downDelta < 0 {
		downDelta = 0
	}
	if upDelta == 0 && downDelta == 0 {
		return nil
	}
	if err := InitDB(dbPath); err != nil {
		return err
	}
	now := time.Now().Unix()
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO app_traffic (app_name, up_bytes, down_bytes, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(app_name) DO UPDATE SET
				up_bytes = app_traffic.up_bytes + excluded.up_bytes,
				down_bytes = app_traffic.down_bytes + excluded.down_bytes,
				updated_at = excluded.updated_at
		`, appName, upDelta, downDelta, now)
		return err
	})
}

// ListAppTraffic returns up to limit app traffic rows sorted by total bytes desc.
func ListAppTraffic(limit int, dbPath string) ([]AppTraffic, error) {
	if limit < 1 {
		limit = 1
	}
	if err := InitDB(dbPath); err != nil {
		return nil, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer con.Close()
	rows, err := con.Query(`
		SELECT app_name, up_bytes, down_bytes, updated_at
		FROM app_traffic
		ORDER BY (up_bytes + down_bytes) DESC, updated_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppTraffic
	for rows.Next() {
		var s AppTraffic
		if err := rows.Scan(&s.AppName, &s.UpBytes, &s.DownBytes, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClearAppTraffic removes all rows from app_traffic.
func ClearAppTraffic(dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM app_traffic")
		return err
	})
}

func loadExceptions(con *sql.DB, profileID int64) ([]BypassException, error) {
	rows, err := con.Query(
		"SELECT id, profile_id, pos, name, action, apps, targets, updated_at FROM bypass_exceptions WHERE profile_id=? ORDER BY pos ASC, id ASC",
		profileID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BypassException
	for rows.Next() {
		var e BypassException
		if err := rows.Scan(&e.ID, &e.ProfileID, &e.Pos, &e.Name, &e.Action, &e.Apps, &e.Targets, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListBypassProfiles returns all bypass profiles with their exceptions.
func ListBypassProfiles(dbPath string) ([]BypassProfile, error) {
	if err := InitDB(dbPath); err != nil {
		return nil, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer con.Close()
	rows, err := con.Query("SELECT id, name, mode, sort_order, updated_at FROM bypass_profiles ORDER BY sort_order ASC, id ASC")
	if err != nil {
		return nil, err
	}
	var out []BypassProfile
	for rows.Next() {
		var p BypassProfile
		if err := rows.Scan(&p.ID, &p.Name, &p.Mode, &p.SortOrder, &p.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		excs, err := loadExceptions(con, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Exceptions = excs
	}
	return out, nil
}

// GetBypassProfile returns a single bypass profile by id, or nil if not found.
func GetBypassProfile(pid int64, dbPath string) (*BypassProfile, error) {
	if err := InitDB(dbPath); err != nil {
		return nil, err
	}
	con, err := Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer con.Close()
	var p BypassProfile
	err = con.QueryRow("SELECT id, name, mode, sort_order, updated_at FROM bypass_profiles WHERE id=?", pid).
		Scan(&p.ID, &p.Name, &p.Mode, &p.SortOrder, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	excs, err := loadExceptions(con, p.ID)
	if err != nil {
		return nil, err
	}
	p.Exceptions = excs
	return &p, nil
}

func normProfileMode(mode string) string {
	switch mode {
	case "tunnel", "direct":
		return mode
	default:
		return ""
	}
}

func normExcAction(action string) string {
	if action == "proxy" {
		return "proxy"
	}
	return "direct"
}

// CreateBypassProfile inserts a new bypass profile and returns its ID.
func CreateBypassProfile(name, mode, dbPath string) (int64, error) {
	if err := InitDB(dbPath); err != nil {
		return 0, err
	}
	m := normProfileMode(mode)
	now := time.Now().Unix()
	var id int64
	err := WithTx(dbPath, func(tx *sql.Tx) error {
		var order int
		if err := tx.QueryRow("SELECT COALESCE(MAX(sort_order), -1) + 1 FROM bypass_profiles").Scan(&order); err != nil {
			return err
		}
		res, err := tx.Exec(
			"INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
			name, m, order, now,
		)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// UpdateBypassProfile updates name and/or mode (nil pointers are left unchanged).
func UpdateBypassProfile(pid int64, name, mode *string, dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	var sets []string
	var vals []any
	if name != nil {
		sets = append(sets, "name=?")
		vals = append(vals, *name)
	}
	if mode != nil {
		sets = append(sets, "mode=?")
		vals = append(vals, normProfileMode(*mode))
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at=?")
	vals = append(vals, time.Now().Unix(), pid)
	q := "UPDATE bypass_profiles SET " + strings.Join(sets, ", ") + " WHERE id=?"
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec(q, vals...)
		return err
	})
}

// DeleteBypassProfile deletes a profile (cascading exceptions) and clears active_bypass_profile_id if it matched.
func DeleteBypassProfile(pid int64, dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	return WithTx(dbPath, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM bypass_profiles WHERE id=?", pid); err != nil {
			return err
		}
		var active string
		err := tx.QueryRow("SELECT value FROM kv WHERE key='active_bypass_profile_id'").Scan(&active)
		if err == nil && active == strconv.FormatInt(pid, 10) {
			if _, err := tx.Exec("INSERT OR REPLACE INTO kv (key, value) VALUES ('active_bypass_profile_id', '')"); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetActiveBypassProfileID returns the active bypass profile ID, or nil if unset.
func GetActiveBypassProfileID(dbPath string) (*int64, error) {
	raw, err := GetKV("active_bypass_profile_id", "", dbPath)
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return nil, nil
	}
	return &id, nil
}

// SetActiveBypassProfileID persists the active bypass profile ID (nil clears it).
func SetActiveBypassProfileID(pid *int64, dbPath string) error {
	val := ""
	if pid != nil {
		val = strconv.FormatInt(*pid, 10)
	}
	return SetKV("active_bypass_profile_id", val, dbPath)
}

// GetActiveBypassProfile returns the currently active bypass profile, clearing stale IDs.
func GetActiveBypassProfile(dbPath string) (*BypassProfile, error) {
	pid, err := GetActiveBypassProfileID(dbPath)
	if err != nil || pid == nil {
		return nil, err
	}
	prof, err := GetBypassProfile(*pid, dbPath)
	if err != nil {
		return nil, err
	}
	if prof == nil {
		_ = SetActiveBypassProfileID(nil, dbPath)
	}
	return prof, nil
}

// CreateBypassException appends a new exception to profileID and returns its ID.
func CreateBypassException(profileID int64, name, action, apps, targets, dbPath string) (int64, error) {
	if err := InitDB(dbPath); err != nil {
		return 0, err
	}
	act := normExcAction(action)
	now := time.Now().Unix()
	var id int64
	err := WithTx(dbPath, func(tx *sql.Tx) error {
		var pos int
		if err := tx.QueryRow("SELECT COALESCE(MAX(pos), -1) + 1 FROM bypass_exceptions WHERE profile_id=?", profileID).Scan(&pos); err != nil {
			return err
		}
		res, err := tx.Exec(
			"INSERT INTO bypass_exceptions (profile_id, pos, name, action, apps, targets, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			profileID, pos, name, act, apps, targets, now,
		)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// UpdateBypassException updates any non-nil fields on an exception row.
func UpdateBypassException(eid int64, name, action, apps, targets *string, dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	var sets []string
	var vals []any
	if name != nil {
		sets = append(sets, "name=?")
		vals = append(vals, *name)
	}
	if action != nil {
		sets = append(sets, "action=?")
		vals = append(vals, normExcAction(*action))
	}
	if apps != nil {
		sets = append(sets, "apps=?")
		vals = append(vals, *apps)
	}
	if targets != nil {
		sets = append(sets, "targets=?")
		vals = append(vals, *targets)
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at=?")
	vals = append(vals, time.Now().Unix(), eid)
	q := "UPDATE bypass_exceptions SET " + strings.Join(sets, ", ") + " WHERE id=?"
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec(q, vals...)
		return err
	})
}

// DeleteBypassException removes an exception row by ID.
func DeleteBypassException(eid int64, dbPath string) error {
	if err := InitDB(dbPath); err != nil {
		return err
	}
	return WithTx(dbPath, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM bypass_exceptions WHERE id=?", eid)
		return err
	})
}
