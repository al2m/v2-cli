package subs

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

// DefaultUA is the default HTTP User-Agent sent when fetching subscriptions.
const DefaultUA = "v2rayN/7.15"

// Meta holds subscription usage and title metadata.
type Meta struct {
	Title     string `json:"title"`
	Upload    int64  `json:"upload"`
	Download  int64  `json:"download"`
	Total     int64  `json:"total"`
	Expire    int64  `json:"expire"`
	UpdatedAt int64  `json:"updated_at"`
}

// Subscription represents a stored subscription with its ordered server list.
type Subscription struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	URL       string      `json:"url"`
	UserAgent string      `json:"user_agent"`
	HWID      string      `json:"hwid"`
	Meta      Meta        `json:"meta"`
	Servers   []db.Server `json:"servers"`
}

func kernelRelease() string {
	var uts unix.Utsname
	if err := unix.Uname(&uts); err != nil {
		return "6.0"
	}
	b := make([]byte, 0, len(uts.Release))
	for _, c := range uts.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	if len(b) == 0 {
		return "6.0"
	}
	return string(b)
}

func portOpen(host string, port int, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func buildHeaders(ua, subHWID, dbPath string) http.Header {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		ua = DefaultUA
	}
	h := http.Header{}
	h.Set("User-Agent", ua)
	if hw, err := db.GetHWIDSettings(dbPath); err == nil && hw.Enabled {
		id := strings.TrimSpace(hw.HWID)
		if id == "" {
			id = strings.TrimSpace(subHWID)
		}
		if id != "" {
			h.Set("x-hwid", id)
			h.Set("x-device-os", "Linux")
			h.Set("x-ver-os", kernelRelease())
			h.Set("x-device-model", "PC")
		}
	}
	return h
}

func doFetch(rawURL string, hdrs http.Header, timeout time.Duration, proxyURL string) (string, map[string]string, error) {
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	if proxyURL != "" {
		pu, err := url.Parse(proxyURL)
		if err != nil {
			return "", nil, err
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header = hdrs.Clone()
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, err
	}
	outHdrs := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			outHdrs[strings.ToLower(k)] = vals[0]
		}
	}
	return string(body), outHdrs, nil
}

// fetchURL tries direct HTTP(S) first, then retries via the local proxy if open.
var fetchURL = func(rawURL string, hdrs http.Header, timeout time.Duration) (string, map[string]string, error) {
	body, outHdrs, err := doFetch(rawURL, hdrs, timeout, "")
	if err == nil {
		return body, outHdrs, nil
	}
	if !portOpen(paths.LocalProxyHost, paths.LocalProxyPort, 250*time.Millisecond) {
		return "", nil, err
	}
	proxy := fmt.Sprintf("http://%s:%d", paths.LocalProxyHost, paths.LocalProxyPort)
	return doFetch(rawURL, hdrs, timeout, proxy)
}

// ListSubscriptions loads all subscriptions and their ordered servers from SQLite.
func ListSubscriptions(dbPath string) ([]Subscription, error) {
	if err := db.InitDB(dbPath); err != nil {
		return nil, err
	}
	con, err := db.Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer con.Close()

	subRows, err := con.Query(`
		SELECT id, name, url, user_agent, hwid, title, upload, download, total, expire, updated_at
		FROM subscriptions ORDER BY sort_order, rowid
	`)
	if err != nil {
		return nil, err
	}
	var subs []Subscription
	for subRows.Next() {
		var s Subscription
		if err := subRows.Scan(
			&s.ID, &s.Name, &s.URL, &s.UserAgent, &s.HWID,
			&s.Meta.Title, &s.Meta.Upload, &s.Meta.Download, &s.Meta.Total, &s.Meta.Expire, &s.Meta.UpdatedAt,
		); err != nil {
			subRows.Close()
			return nil, err
		}
		subs = append(subs, s)
	}
	if err := subRows.Err(); err != nil {
		subRows.Close()
		return nil, err
	}
	subRows.Close()

	srvRows, err := con.Query(`
		SELECT sub_id, remarks, is_header, protocol, address, port, uuid, encryption, flow,
		       network, security, sni, alpn, fp, pbk, sid, spx, path, host, mode,
		       service_name, authority, extra, allow_insecure, method
		FROM servers ORDER BY sub_id, pos, id
	`)
	if err != nil {
		return nil, err
	}
	defer srvRows.Close()

	bySub := make(map[string][]db.Server)
	for srvRows.Next() {
		var subID string
		var srv db.Server
		var isHdr, allowIns int
		if err := srvRows.Scan(
			&subID, &srv.Remarks, &isHdr, &srv.Protocol, &srv.Address, &srv.Port, &srv.UUID,
			&srv.Encryption, &srv.Flow, &srv.Network, &srv.Security, &srv.SNI, &srv.ALPN,
			&srv.FP, &srv.PBK, &srv.SID, &srv.SPX, &srv.Path, &srv.Host, &srv.Mode,
			&srv.ServiceName, &srv.Authority, &srv.Extra, &allowIns, &srv.Method,
		); err != nil {
			return nil, err
		}
		srv.IsHeader = isHdr != 0
		srv.AllowInsecure = allowIns != 0
		bySub[subID] = append(bySub[subID], srv)
	}
	if err := srvRows.Err(); err != nil {
		return nil, err
	}
	for i := range subs {
		subs[i].Servers = bySub[subs[i].ID]
	}
	return subs, nil
}

// GetActiveSubID returns the active subscription ID, falling back to the first subscription.
func GetActiveSubID(dbPath string) (string, error) {
	val, err := db.GetKV("active_sub_id", "", dbPath)
	if err != nil {
		return "", err
	}
	subs, err := ListSubscriptions(dbPath)
	if err != nil || len(subs) == 0 {
		return "", err
	}
	for _, s := range subs {
		if s.ID == val {
			return val, nil
		}
	}
	return subs[0].ID, nil
}

// SetActiveSubID persists the active subscription ID.
func SetActiveSubID(subID, dbPath string) error {
	return db.SetKV("active_sub_id", subID, dbPath)
}

func applyFetched(tx *sql.Tx, sid, nameFallback, raw string, hdrs map[string]string) (int, error) {
	servers := ParseSubBody(raw)
	info := ParseUserinfo(hdrs["subscription-userinfo"])
	title := DecodeProfileTitle(hdrs["profile-title"])
	if title == "" {
		title = nameFallback
	}
	now := time.Now().Unix()
	if _, err := tx.Exec(`
		UPDATE subscriptions
		SET title=?, upload=?, download=?, total=?, expire=?, updated_at=?,
		    name=CASE WHEN name='' THEN ? ELSE name END
		WHERE id=?
	`, title, info.Upload, info.Download, info.Total, info.Expire, now, title, sid); err != nil {
		return 0, err
	}
	if len(servers) > 0 {
		if err := db.InsertServers(tx, sid, servers); err != nil {
			return 0, err
		}
	}
	realCnt := 0
	for _, s := range servers {
		if !s.IsHeader {
			realCnt++
		}
	}
	return realCnt, nil
}

// UpdateSubscription fetches updates for subID (or all subscriptions if subID is empty).
// Returns updated subscriptions list, total non-header servers parsed, and per-subscription error strings.
func UpdateSubscription(subID, dbPath string) ([]Subscription, int, []string, error) {
	subs, err := ListSubscriptions(dbPath)
	if err != nil {
		return nil, 0, nil, err
	}
	var targets []Subscription
	for _, s := range subs {
		if subID == "" || s.ID == subID {
			targets = append(targets, s)
		}
	}
	var errs []string
	if subID != "" && len(targets) == 0 {
		return subs, 0, []string{fmt.Sprintf("Подписка не найдена: %s", subID)}, nil
	}
	totalReal := 0
	for _, sub := range targets {
		label := sub.Name
		if label == "" {
			label = sub.ID
		}
		u := strings.TrimSpace(sub.URL)
		if u == "" {
			if subID != "" {
				errs = append(errs, fmt.Sprintf("%s: пустой URL", label))
			}
			continue
		}
		hdrs := buildHeaders(sub.UserAgent, sub.HWID, dbPath)
		raw, respHdrs, err := fetchURL(u, hdrs, 8*time.Second)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", label, err))
			continue
		}
		var cnt int
		err = db.WithTx(dbPath, func(tx *sql.Tx) error {
			var inner error
			cnt, inner = applyFetched(tx, sub.ID, sub.Name, raw, respHdrs)
			return inner
		})
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", label, err))
			continue
		}
		totalReal += cnt
		if cnt == 0 {
			errs = append(errs, fmt.Sprintf("%s: серверы не найдены", label))
		}
	}
	updated, err := ListSubscriptions(dbPath)
	return updated, totalReal, errs, err
}

// AddSubscription validates url, fetches its contents, inserts into SQLite, and marks it active.
func AddSubscription(rawURL, name, dbPath string) (Subscription, int, error) {
	cleanURL := strings.TrimSpace(rawURL)
	if cleanURL == "" {
		return Subscription{}, 0, errors.New("URL подписки пустой")
	}
	parsed, err := url.Parse(cleanURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Subscription{}, 0, errors.New("Поддерживаются только http:// и https:// URL")
	}
	if err := db.InitDB(dbPath); err != nil {
		return Subscription{}, 0, err
	}
	hw, err := db.GetHWIDSettings(dbPath)
	if err != nil {
		return Subscription{}, 0, err
	}
	sid := "sub_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	fallbackName := strings.TrimSpace(name)
	if fallbackName == "" {
		fallbackName = parsed.Host
	}
	if fallbackName == "" {
		fallbackName = "Подписка"
	}
	hdrs := buildHeaders(DefaultUA, hw.HWID, dbPath)
	raw, respHdrs, err := fetchURL(cleanURL, hdrs, 8*time.Second)
	if err != nil {
		return Subscription{}, 0, err
	}
	servers := ParseSubBody(raw)
	info := ParseUserinfo(respHdrs["subscription-userinfo"])
	title := DecodeProfileTitle(respHdrs["profile-title"])
	finalName := strings.TrimSpace(name)
	if finalName == "" {
		finalName = title
	}
	if finalName == "" {
		finalName = fallbackName
	}
	storedTitle := title
	if storedTitle == "" {
		storedTitle = finalName
	}
	now := time.Now().Unix()
	err = db.WithTx(dbPath, func(tx *sql.Tx) error {
		var maxOrd int
		if err := tx.QueryRow("SELECT COALESCE(MAX(sort_order), -1) FROM subscriptions").Scan(&maxOrd); err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO subscriptions
			(id, name, url, user_agent, hwid, title, upload, download, total, expire, updated_at, sort_order)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		`, sid, finalName, cleanURL, DefaultUA, hw.HWID, storedTitle,
			info.Upload, info.Download, info.Total, info.Expire, now, maxOrd+1,
		); err != nil {
			return err
		}
		if err := db.InsertServers(tx, sid, servers); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT OR REPLACE INTO kv (key, value) VALUES ('active_sub_id', ?)", sid)
		return err
	})
	if err != nil {
		return Subscription{}, 0, err
	}
	realCnt := 0
	for _, s := range servers {
		if !s.IsHeader {
			realCnt++
		}
	}
	subs, err := ListSubscriptions(dbPath)
	if err != nil {
		return Subscription{}, realCnt, err
	}
	for _, s := range subs {
		if s.ID == sid {
			return s, realCnt, nil
		}
	}
	return subs[len(subs)-1], realCnt, nil
}

// DeleteSubscription removes a subscription and its servers, selecting the next available active ID.
func DeleteSubscription(subID, dbPath string) error {
	if err := db.InitDB(dbPath); err != nil {
		return err
	}
	return db.WithTx(dbPath, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM servers WHERE sub_id = ?", subID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM subscriptions WHERE id = ?", subID); err != nil {
			return err
		}
		var cur string
		err := tx.QueryRow("SELECT value FROM kv WHERE key='active_sub_id'").Scan(&cur)
		if err == nil && cur == subID {
			var nxt string
			_ = tx.QueryRow("SELECT id FROM subscriptions ORDER BY sort_order, rowid LIMIT 1").Scan(&nxt)
			if _, err := tx.Exec("INSERT OR REPLACE INTO kv (key, value) VALUES ('active_sub_id', ?)", nxt); err != nil {
				return err
			}
		}
		return nil
	})
}
