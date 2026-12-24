package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const backupFixture = `{"theme":"dark","game_region":"US","public_ids":["fixture"],"sources":[{"id":"manual-1","url":"https://fixture.example/list","enabled":true}],"rules":[{"domain":"example.org","kind":"user","group":"proxy","scope":"exact","transport":"any","enabled":true}],"auto_update":true}`

func TestPortableBackup(t *testing.T) {
	pass := "temporary fixture passphrase"
	data, err := exportBackup(pass, []byte(backupFixture))
	if err != nil || bytes.Contains(data, []byte("fixture.example")) {
		t.Fatal("archive is not protected")
	}
	other, err := exportBackup(pass, []byte(backupFixture))
	if err != nil || bytes.Equal(data, other) {
		t.Fatal("backup must not reuse random salt or nonce")
	}
	plain, err := importBackup(pass, data)
	var restored preferences
	if err != nil || json.Unmarshal(plain, &restored) != nil || len(restored.Rules) != 1 || len(restored.Sources) != 1 || len(restored.Public) != 1 || restored.AutoUpdate || restored.GameRegion != "US" {
		t.Fatal("unexpected restored preferences")
	}
	if _, err = importBackup("different passphrase", data); err == nil {
		t.Fatal("wrong password accepted")
	}
	data[len(data)-1] ^= 1
	if _, err = importBackup(pass, data); err == nil {
		t.Fatal("damaged backup accepted")
	}
	if _, err = importBackup(pass, data[:25]); err == nil {
		t.Fatal("truncated backup accepted")
	}
	if _, err = exportBackup("short", plain); err == nil {
		t.Fatal("short password accepted")
	}
}
func TestBackupAllowlist(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(backupFixture, "https://", "http://", 1),
		strings.Replace(backupFixture, "example.org", "invalid domain", 1),
		strings.Replace(backupFixture, "manual-1", "public-1", 1),
		strings.Replace(backupFixture, "\"dark\"", "\"bad\"", 1),
		strings.Replace(backupFixture, "\"proxy\"", "\"unknown\"", 1),
		strings.Replace(backupFixture, "{", "{\"nodes\":[],", 1),
		strings.Replace(backupFixture, "\"domain\":", "\"script\":true,\"domain\":", 1),
		backupFixture + "{}", strings.Repeat(" ", maxConfig+1),
	} {
		if _, err := portablePreferences([]byte(bad)); err == nil {
			t.Fatal("accepted invalid settings")
		}
	}
}
func TestMaintenanceDoesNotEchoErrors(t *testing.T) {
	var out bytes.Buffer
	runMaintenance(strings.NewReader(`{"action":"import","archive":"bad","password":"dummy private value"}`), &out)
	if strings.TrimSpace(out.String()) != `{"status":"error"}` {
		t.Fatal("unsafe error reply")
	}
}
