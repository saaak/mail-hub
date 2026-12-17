package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T, secret string) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "mailhub.db"), secret)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAccountSecrets(t *testing.T) {
	st := openTestStore(t, "test-secret")
	acc := &Account{
		Name: "Gmail", Email: "me@gmail.com", Host: "imap.gmail.com", Port: 993,
		Security: "tls", Username: "me@gmail.com", Password: "app-password",
		Enabled: true, PollIntervalSec: 60,
	}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if acc.ID == 0 {
		t.Fatal("account id not set")
	}

	var stored string
	if err := st.db.QueryRow(`SELECT password FROM accounts WHERE id = ?`, acc.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "app-password" || !strings.HasPrefix(stored, encPrefix) {
		t.Fatalf("password was not encrypted at rest: %q", stored)
	}

	got, err := st.GetAccount(acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Password != "app-password" {
		t.Fatalf("decrypted password = %q", got.Password)
	}

	// Empty password on update keeps the stored secret.
	got.Name = "Gmail 2"
	got.Password = ""
	if err := st.UpdateAccount(got); err != nil {
		t.Fatal(err)
	}
	got2, err := st.GetAccount(acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Name != "Gmail 2" || got2.Password != "app-password" {
		t.Fatalf("after update: name=%q pwd=%q", got2.Name, got2.Password)
	}

	// A new password replaces the old one.
	got2.Password = "new-password"
	if err := st.UpdateAccount(got2); err != nil {
		t.Fatal(err)
	}
	got3, _ := st.GetAccount(acc.ID)
	if got3.Password != "new-password" {
		t.Fatalf("new password = %q", got3.Password)
	}

	// Sync state round trip.
	if err := st.SetAccountSync(acc.ID, 42, 100); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAccountPolled(acc.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	got4, _ := st.GetAccount(acc.ID)
	if got4.UIDValidity != 42 || got4.LastUID != 100 || got4.LastPollAt.IsZero() {
		t.Fatalf("sync state: %+v", got4)
	}
}

func TestWrongSecretCannotDecrypt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mailhub.db")
	st, err := Open(path, "secret-a")
	if err != nil {
		t.Fatal(err)
	}
	acc := &Account{Host: "h", Username: "u", Password: "p", Enabled: true}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	st2, err := Open(path, "secret-b")
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if _, err := st2.GetAccount(acc.ID); err == nil {
		t.Fatal("expected decrypt error with a different secret")
	}
}

func TestChannelsRoutesAndMessages(t *testing.T) {
	st := openTestStore(t, "")

	acc := &Account{Host: "imap.example.com", Username: "u", Password: "p", Enabled: true, PollIntervalSec: 30}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatal(err)
	}

	ch1 := &Channel{Name: "Bark", Type: "bark", Config: `{"device_key":"k"}`, Enabled: true}
	ch2 := &Channel{Name: "ntfy", Type: "ntfy", Config: `{"topic":"t"}`, Enabled: false}
	if err := st.CreateChannel(ch1); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChannel(ch2); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAccountChannels(acc.ID, []int64{ch1.ID, ch2.ID}); err != nil {
		t.Fatal(err)
	}
	ids, _ := st.AccountChannels(acc.ID)
	if len(ids) != 2 {
		t.Fatalf("routes = %v", ids)
	}
	// Disabled channels are excluded from delivery.
	deliver, err := st.ChannelsForAccount(acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(deliver) != 1 || deliver[0].ID != ch1.ID {
		t.Fatalf("deliver channels = %+v", deliver)
	}
	if err := st.SetAccountChannels(0, []int64{ch1.ID}); err != nil {
		t.Fatal(err)
	}
	capture, _ := st.AccountChannels(0)
	if len(capture) != 1 || capture[0] != ch1.ID {
		t.Fatalf("capture routes = %v", capture)
	}

	msg := &Message{
		DedupeKey: "imap:1:2:3", Source: "imap", AccountID: acc.ID, UID: 3,
		Subject: "登录验证码", FromAddr: "noreply@example.com", Date: time.Now(),
		TextBody: "您的验证码是 123456", HasCode: true, Code: "123456", ExtractMethod: "rule",
		Raw: []byte("raw"), Size: 3,
	}
	id, inserted, err := st.InsertMessage(msg)
	if err != nil || !inserted {
		t.Fatalf("InsertMessage: inserted=%v err=%v", inserted, err)
	}
	id2, inserted2, err := st.InsertMessage(&Message{DedupeKey: msg.DedupeKey, Source: "imap", AccountID: acc.ID, TextBody: "dup"})
	if err != nil {
		t.Fatal(err)
	}
	if inserted2 || id2 != id {
		t.Fatalf("duplicate insert: inserted=%v id=%d (want id %d)", inserted2, id2, id)
	}

	if err := st.SetMessagePushed(id); err != nil {
		t.Fatal(err)
	}
	if err := st.AddPushLog(id, ch1.ID, "sent", ""); err != nil {
		t.Fatal(err)
	}
	logs, _ := st.PushLogs(id)
	if len(logs) != 1 || logs[0].Status != "sent" {
		t.Fatalf("push logs = %+v", logs)
	}

	got, err := st.GetMessage(id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Pushed || !got.HasCode || got.Code != "123456" || string(got.Raw) != "raw" || got.AccountName != "" {
		t.Fatalf("message = %+v", got)
	}

	list, err := st.ListMessages(MessageFilter{Query: "123456"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("search result = %+v", list)
	}
	if len(list[0].TextBody) != 0 || !strings.Contains(list[0].Snippet, "123456") {
		t.Fatalf("list should carry a snippet, not the full body: %+v", list[0])
	}
	imapList, _ := st.ListMessages(MessageFilter{Source: "imap"})
	smtpList, _ := st.ListMessages(MessageFilter{Source: "smtp"})
	if len(imapList) != 1 || len(smtpList) != 0 {
		t.Fatalf("source filter: imap=%d smtp=%d", len(imapList), len(smtpList))
	}

	// Prune keeps the newest N.
	for i := 0; i < 4; i++ {
		_, _, err := st.InsertMessage(&Message{
			DedupeKey: "smtp:" + string(rune('a'+i)), Source: "smtp", TextBody: "x",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PruneMessages(2); err != nil {
		t.Fatal(err)
	}
	all, _ := st.ListMessages(MessageFilter{Limit: 10})
	if len(all) != 2 {
		t.Fatalf("after prune: %d messages", len(all))
	}
	if logs, _ := st.PushLogs(id); len(logs) != 0 {
		t.Fatalf("push log of pruned message should be gone, got %d", len(logs))
	}

	// Deleting a channel removes only its routes.
	if err := st.DeleteChannel(ch1.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := st.AccountChannels(acc.ID); len(ids) != 1 || ids[0] != ch2.ID {
		t.Fatalf("routes after channel delete = %v", ids)
	}
	if ids, _ := st.AccountChannels(0); len(ids) != 0 {
		t.Fatalf("capture routes after channel delete = %v", ids)
	}

	// Deleting an account removes its messages.
	_, _, _ = st.InsertMessage(&Message{DedupeKey: "imap:1:9:9", Source: "imap", AccountID: acc.ID})
	if err := st.DeleteAccount(acc.ID); err != nil {
		t.Fatal(err)
	}
	left, _ := st.ListMessages(MessageFilter{Source: "imap"})
	if len(left) != 0 {
		t.Fatalf("messages of deleted account remain: %d", len(left))
	}
}

func TestListMessagesByAccount(t *testing.T) {
	st := openTestStore(t, "")
	acc := &Account{Host: "h", Username: "u", Password: "p", Enabled: true}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertMessage(&Message{DedupeKey: "imap-1", Source: "imap", AccountID: acc.ID, TextBody: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertMessage(&Message{DedupeKey: "smtp-1", Source: "smtp", AccountID: 0, TextBody: "two"}); err != nil {
		t.Fatal(err)
	}
	capID := int64(0)
	capture, err := st.ListMessages(MessageFilter{AccountID: &capID})
	if err != nil {
		t.Fatal(err)
	}
	if len(capture) != 1 || capture[0].DedupeKey != "smtp-1" {
		t.Fatalf("capture filter = %+v", capture)
	}
	mine, err := st.ListMessages(MessageFilter{AccountID: &acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].DedupeKey != "imap-1" {
		t.Fatalf("account filter = %+v", mine)
	}
	all, _ := st.ListMessages(MessageFilter{})
	if len(all) != 2 {
		t.Fatalf("all = %d", len(all))
	}
}
