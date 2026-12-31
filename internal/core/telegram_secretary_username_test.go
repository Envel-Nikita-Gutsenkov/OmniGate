package core

import (
	"context"
	"testing"
	"time"

	"private-gateway/internal/adapters"
)

func TestSecretaryUsernameWhitelistConfigAndIngest(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()

	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001, @exampleuser", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveTelegramSecretaryConfig with @username: %v", err)
	}
	if acc.Config["allowed_user_ids"] != "100000001" || acc.Config["allowed_usernames"] != "exampleuser" {
		t.Fatalf("stored whitelist config = %+v", acc.Config)
	}
	st := svc.TelegramSecretaryStats(ctx)
	if len(st.AllowedUserIDs) != 1 || st.AllowedUserIDs[0] != 100000001 ||
		len(st.AllowedUsernames) != 1 || st.AllowedUsernames[0] != "exampleuser" {
		t.Fatalf("stats whitelist = ids %v names %v", st.AllowedUserIDs, st.AllowedUsernames)
	}

	invalid, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		AccountID: acc.ID, AllowedUserIDs: "abc", Enabled: true,
	})
	if err == nil {
		t.Fatalf("invalid username was accepted: %+v", invalid)
	}

	now := time.Now().Unix()
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc_rm", ConnectionKind: "business",
		OwnerUserID: 555001, Username: "exampleuser", UserChatID: 555001, ChatID: "555001",
		CanReply: true, IsEnabled: true, Ts: now,
	}})
	if status, ok := svc.secretaryConnectionState(ctx, acc.ID, "bc_rm"); !ok || status != "approved" {
		t.Fatalf("username-whitelisted connection state = %q ok=%v", status, ok)
	}
	if !svc.secretaryOwnerAllowed(acc, "bc_rm") {
		t.Fatal("secretaryOwnerAllowed rejected username-whitelisted connection")
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "owner_message", OwnerUserID: 555001, Username: "exampleuser",
		ChatID: "555001", Message: &adapters.Message{ID: "1", ChatID: "555001", Text: "/status", Date: now}, Ts: now,
	}})
	var dropped int
	_ = svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND kind='owner_message' AND dropped=1`, acc.ID).Scan(&dropped)
	if dropped != 0 {
		t.Fatalf("username-whitelisted owner_message dropped = %d", dropped)
	}
}
