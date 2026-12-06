package cli

import (
	"context"
	"testing"
)

func TestConnectAll_ConnectsMissingPairsIdempotently(t *testing.T) {
	cliEnv(t)
	ctx := context.Background()
	c, err := newContainer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var ids [3]string
	for i, email := range []string{"a@example.test", "b@example.test", "c@example.test"} {
		id, err := c.user.AdminCreateUser(ctx, "User", email, "secretpass")
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id.String()
	}
	users, err := c.users.ListActiveUserIDs(ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("active users = %v, %v", users, err)
	}
	if err := c.links.ConnectUsers(ctx, users[0], users[1]); err != nil {
		t.Fatal(err)
	}

	if n, err := connectAll(ctx, c); err != nil || n != 2 {
		t.Fatalf("first run created %d, %v; want 2", n, err)
	}
	if n, err := connectAll(ctx, c); err != nil || n != 0 {
		t.Fatalf("second run created %d, %v; want 0", n, err)
	}
}

func TestConnectAll_RepairsOneDirectionalLink(t *testing.T) {
	cliEnv(t)
	ctx := context.Background()
	c, err := newContainer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, email := range []string{"a@example.test", "b@example.test"} {
		if _, err := c.user.AdminCreateUser(ctx, "User", email, "secretpass"); err != nil {
			t.Fatal(err)
		}
	}
	users, err := c.users.ListActiveUserIDs(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("active users = %v, %v", users, err)
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO users_connections (user_id, connected_user_id) VALUES (?, ?)`, users[0].String(), users[1].String()); err != nil {
		t.Fatal(err)
	}

	if n, err := connectAll(ctx, c); err != nil || n != 1 {
		t.Fatalf("first run created %d, %v; want 1", n, err)
	}
	back, err := c.links.ConnectedUserIDs(ctx, users[1])
	if err != nil || len(back) != 1 || back[0] != users[0] {
		t.Fatalf("reverse direction = %v, %v", back, err)
	}
	if n, err := connectAll(ctx, c); err != nil || n != 0 {
		t.Fatalf("second run created %d, %v; want 0", n, err)
	}
}

func TestConnectAll_SkipsUnverifiedEmails(t *testing.T) {
	cliEnv(t)
	ctx := context.Background()
	c, err := newContainer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, email := range []string{"a@example.test", "b@example.test", "pending@example.test"} {
		if _, err := c.user.AdminCreateUser(ctx, "User", email, "secretpass"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.db.ExecContext(ctx, `UPDATE users SET email_verified = ? WHERE email = ?`, false, "pending@example.test"); err != nil {
		t.Fatal(err)
	}
	users, err := c.users.ListActiveUserIDs(ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("active users = %v, %v", users, err)
	}
	pending := users[2]

	if n, err := connectAll(ctx, c); err != nil || n != 1 {
		t.Fatalf("connect-all created %d, %v; want 1 (the two verified users)", n, err)
	}
	if linked, err := c.links.ConnectedUserIDs(ctx, pending); err != nil || len(linked) != 0 {
		t.Fatalf("unverified user connections = %v, %v; want none", linked, err)
	}
}
