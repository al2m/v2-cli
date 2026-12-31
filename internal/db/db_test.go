package db

import (
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func strPtr(s string) *string { return &s }

func TestSchemaInitAndDefaults(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}

	con, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer con.Close()

	rows, err := con.Query("SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables[name] = true
	}
	rows.Close()

	for _, exp := range []string{"kv", "subscriptions", "servers", "traffic_stats", "app_traffic", "bypass_profiles", "bypass_exceptions"} {
		if !tables[exp] {
			t.Fatalf("missing table %s", exp)
		}
	}

	if v, _ := GetKV("mode", "", dbPath); v != "tun" {
		t.Fatalf("mode = %q, want tun", v)
	}
	if v, _ := GetKV("hwid_enabled", "", dbPath); v != "1" {
		t.Fatalf("hwid_enabled = %q, want 1", v)
	}
	if v, _ := GetKV("hwid", "", dbPath); v == "" {
		t.Fatalf("expected non-empty hwid")
	}

	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("db perm = %o, want 0600", info.Mode().Perm())
	}
}

func TestKVRoundtrip(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if v, ok, err := GetKVLookup("missing", dbPath); err != nil || ok || v != "" {
		t.Fatalf("expected missing, got (%q, %v, %v)", v, ok, err)
	}
	if v, err := GetKV("missing", "fallback", dbPath); err != nil || v != "fallback" {
		t.Fatalf("expected fallback, got %q (%v)", v, err)
	}
	if err := SetKV("theme", "nord", dbPath); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetKV("theme", "", dbPath); v != "nord" {
		t.Fatalf("theme = %q", v)
	}
	if err := SetKV("theme", "gruvbox", dbPath); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetKV("theme", "", dbPath); v != "gruvbox" {
		t.Fatalf("theme = %q", v)
	}
}

func TestHWIDSetRegenToggle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	hw, err := GetHWIDSettings(dbPath)
	if err != nil || !hw.Enabled || hw.HWID == "" {
		t.Fatalf("bad initial hwid: %+v %v", hw, err)
	}
	if err := SetHWID("  custom-hwid-123  ", dbPath); err != nil {
		t.Fatal(err)
	}
	hw, _ = GetHWIDSettings(dbPath)
	if hw.HWID != "custom-hwid-123" {
		t.Fatalf("got %q", hw.HWID)
	}
	newID, err := RegenHWID(dbPath)
	if err != nil || newID == "custom-hwid-123" {
		t.Fatalf("regen failed: %q %v", newID, err)
	}
	hw, _ = GetHWIDSettings(dbPath)
	if hw.HWID != newID {
		t.Fatalf("mismatch: %q != %q", hw.HWID, newID)
	}
	s1, err := ToggleHWID(dbPath)
	if err != nil || s1 {
		t.Fatalf("toggle1 = %v %v", s1, err)
	}
	s2, err := ToggleHWID(dbPath)
	if err != nil || !s2 {
		t.Fatalf("toggle2 = %v %v", s2, err)
	}
}

func TestSubscriptionCascadeDelete(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	err := WithTx(dbPath, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO subscriptions (id, name, url) VALUES (?, ?, ?)", "sub-1", "Main", "https://example.com/sub"); err != nil {
			return err
		}
		if err := InsertServers(tx, "sub-1", []Server{
			{Remarks: "Node A", Address: "1.2.3.4", Port: 443, UUID: "u1"},
			{Remarks: "Node B", Address: "5.6.7.8", Port: 443, UUID: "u2"},
		}); err != nil {
			return err
		}
		var before int
		if err := tx.QueryRow("SELECT COUNT(*) FROM servers WHERE sub_id='sub-1'").Scan(&before); err != nil {
			return err
		}
		if before != 2 {
			t.Fatalf("before = %d, want 2", before)
		}
		if _, err := tx.Exec("DELETE FROM subscriptions WHERE id='sub-1'"); err != nil {
			return err
		}
		var after int
		if err := tx.QueryRow("SELECT COUNT(*) FROM servers WHERE sub_id='sub-1'").Scan(&after); err != nil {
			return err
		}
		if after != 0 {
			t.Fatalf("after = %d, want 0", after)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitDBRecreatesWhenDeleted(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(dbPath)
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetKV("mode", "", dbPath); v != "tun" {
		t.Fatalf("mode = %q, want tun", v)
	}
}

func TestBypassDefaultsAndCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	profs, err := ListBypassProfiles(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(profs) != 2 || profs[0].Name != "allVPN" || profs[0].Mode != "tunnel" || profs[1].Name != "allDIRECT" || profs[1].Mode != "direct" {
		t.Fatalf("unexpected default profiles: %+v", profs)
	}
	active, err := GetActiveBypassProfile(dbPath)
	if err != nil || active == nil || active.Name != "allVPN" {
		t.Fatalf("unexpected active profile: %+v %v", active, err)
	}

	// Idempotent re-init keeps edits.
	_ = UpdateBypassProfile(profs[0].ID, strPtr("CustomVPN"), nil, dbPath)
	ResetInitCache(dbPath)
	if err := InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	profs2, _ := ListBypassProfiles(dbPath)
	if len(profs2) != 2 || profs2[0].Name != "CustomVPN" {
		t.Fatalf("re-init overwrote profiles: %+v", profs2)
	}

	pid, err := CreateBypassProfile("Основной", "tunnel", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	eid, err := CreateBypassException(pid, "Игры", "direct", "steam, /usr/bin/cs2", "*.ru, 192.168.0.0/16", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = SetActiveBypassProfileID(&pid, dbPath)
	act, _ := GetActiveBypassProfile(dbPath)
	if act == nil || act.ID != pid || len(act.Exceptions) != 1 || act.Exceptions[0].ID != eid {
		t.Fatalf("bad active profile: %+v", act)
	}

	_ = UpdateBypassProfile(pid, strPtr("Работа"), strPtr("direct"), dbPath)
	_ = UpdateBypassException(eid, strPtr("Чат"), strPtr("proxy"), strPtr("telegram"), strPtr("t.me"), dbPath)
	p, _ := GetBypassProfile(pid, dbPath)
	if p.Name != "Работа" || p.Mode != "direct" || p.Exceptions[0].Action != "proxy" || p.Exceptions[0].Targets != "t.me" {
		t.Fatalf("update failed: %+v", p)
	}

	if err := DeleteBypassProfile(pid, dbPath); err != nil {
		t.Fatal(err)
	}
	if aid, _ := GetActiveBypassProfileID(dbPath); aid != nil {
		t.Fatalf("expected active profile cleared, got %v", *aid)
	}
	con, _ := Open(dbPath)
	defer con.Close()
	var cnt int
	_ = con.QueryRow("SELECT COUNT(*) FROM bypass_exceptions").Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected cascaded delete, got %d exceptions", cnt)
	}
}

func TestTrafficAndAppTrafficCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	_ = AddTraffic("k1", "Node A", "s1", 100, 500, dbPath)
	_ = AddTraffic("k2", "Node B", "s1", 1000, 2000, dbPath)
	_ = AddTraffic("k1", "Node A", "s1", 200, 300, dbPath)
	_ = AddTraffic("k1", "Node A", "s1", -50, 0, dbPath)

	rows, err := ListTrafficStats(10, dbPath)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if rows[0].ServerKey != "k2" || rows[1].UpBytes != 300 || rows[1].DownBytes != 800 {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	_ = ClearTrafficStats(dbPath)
	if rows, _ = ListTrafficStats(10, dbPath); len(rows) != 0 {
		t.Fatalf("expected empty after clear")
	}

	_ = AddAppTraffic("Firefox", 100, 900, dbPath)
	_ = AddAppTraffic("Telegram", 50, 150, dbPath)
	_ = AddAppTraffic("Firefox", 200, 300, dbPath)
	_ = AddAppTraffic("Firefox", -10, 0, dbPath)
	arows, err := ListAppTraffic(10, dbPath)
	if err != nil || len(arows) != 2 || arows[0].AppName != "Firefox" || arows[0].UpBytes != 300 || arows[0].DownBytes != 1200 {
		t.Fatalf("unexpected app rows: %+v %v", arows, err)
	}
	_ = ClearAppTraffic(dbPath)
	if arows, _ = ListAppTraffic(10, dbPath); len(arows) != 0 {
		t.Fatalf("expected empty app rows")
	}
}

func TestOpenExistingPythonV2CDBCopy(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	live := filepath.Join(home, ".local", "state", "v2c", "v2c.db")
	src, err := os.Open(live)
	if err != nil {
		t.Skip("no live v2c.db present")
	}
	defer src.Close()

	dstPath := filepath.Join(t.TempDir(), "v2c_copy.db")
	dst, err := os.Create(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		t.Fatal(err)
	}
	_ = dst.Close()

	// Ensure Go driver reads the Python-created DB cleanly without altering schema.
	if err := InitDB(dstPath); err != nil {
		t.Fatal(err)
	}
	if _, err := GetHWIDSettings(dstPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ListBypassProfiles(dstPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ListTrafficStats(10, dstPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ListAppTraffic(10, dstPath); err != nil {
		t.Fatal(err)
	}
}
