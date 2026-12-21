package migrations_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const (
	seedVersion   = "20261228000000"
	seedCodesPath = "../../../currency/seedgen/codes.txt"
	repoRoot      = "../../../.."
	baselineUSDID = "dffc2a06-6f29-4704-8575-31709adee926"

	seedUserA     = "00000000-0000-4000-8000-0000000006a1"
	seedUserB     = "00000000-0000-4000-8000-0000000006a2"
	seedGBPID     = "00000000-0000-4000-8000-0000000006b1"
	seedCustomEUR = "00000000-0000-4000-8000-0000000006b2"
)

// The spec appendix, copied by hand: codes.txt must list exactly these.
const seedAppendix = `AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BRL BSD BTC
BTN BWP BYN BZD CAD CDF CHF CLF CLP CNH CNY COP CRC CUC CUP CVE CZK DJF DKK DOP DZD EGP ERN
ETB EUR FJD FKP GBP GEL GGP GHS GIP GMD GNF GTQ GYD HKD HNL HRK HTG HUF IDR ILS IMP INR IQD
IRR ISK JEP JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL
MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP
PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SLL SOS SRD SSP STD STN SVC
SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU UZS VEF VES VND VUV WST XAF XAG
XAU XCD XCG XDR XOF XPD XPF XPT YER ZAR ZMW ZWG ZWL`

type seedCode struct {
	code      string
	id        string
	symbolHex string
	digits    int
}

func readSeedCodes(t *testing.T) []seedCode {
	t.Helper()
	f, err := os.Open(seedCodesPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []seedCode
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 4 {
			t.Fatalf("codes.txt line %q: want 4 fields", sc.Text())
		}
		d, err := strconv.Atoi(fields[3])
		if err != nil {
			t.Fatalf("codes.txt line %q: %v", sc.Text(), err)
		}
		out = append(out, seedCode{code: fields[0], id: fields[1], symbolHex: fields[2], digits: d})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func seedSymbol(t *testing.T, c seedCode) string {
	t.Helper()
	b, err := hex.DecodeString(c.symbolHex)
	if err != nil {
		t.Fatalf("%s: symbol hex: %v", c.code, err)
	}
	return string(b)
}

func TestSeedCodes(t *testing.T) {
	codes := readSeedCodes(t)
	want := strings.Fields(seedAppendix)
	if len(want) != 173 {
		t.Fatalf("appendix copy has %d codes, want 173", len(want))
	}
	var got []string
	ids := map[string]bool{}
	for _, c := range codes {
		got = append(got, c.code)
		u, err := uuid.Parse(c.id)
		if err != nil || u.Version() != 4 || u.String() != c.id {
			t.Errorf("%s: id %q is not a canonical UUIDv4", c.code, c.id)
		}
		if ids[c.id] {
			t.Errorf("%s: id %s repeats", c.code, c.id)
		}
		ids[c.id] = true
		if s := seedSymbol(t, c); !utf8.ValidString(s) || s == "" || utf8.RuneCountInString(s) > 12 {
			t.Errorf("%s: symbol %q is not a valid short UTF-8 string", c.code, s)
		}
		if c.digits < 0 || c.digits > 4 {
			t.Errorf("%s: digits %d out of 0-4", c.code, c.digits)
		}
	}
	for _, c := range codes {
		if c.code == "USD" && c.id != baselineUSDID {
			t.Errorf("USD id %s, want the baseline %s", c.id, baselineUSDID)
		}
	}
	if !sort.StringsAreSorted(got) {
		t.Error("codes.txt is not sorted by code")
	}
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if strings.Join(got, " ") != strings.Join(sorted, " ") {
		t.Errorf("codes.txt codes differ from the appendix:\n got %v\nwant %v", got, sorted)
	}
}

var (
	seedInsertRe = regexp.MustCompile(`(?m)^SELECT '([0-9a-f-]{36})'(?:::uuid)?, '([A-Z]{3})',`)
	seedHideRe   = regexp.MustCompile(`(?s)c\.id IN \((.*?)\)\nON CONFLICT`)
	seedIDRe     = regexp.MustCompile(`'([0-9a-f-]{36})'`)
)

func TestSeedMigration_Files(t *testing.T) {
	codes := readSeedCodes(t)
	var wantPairs, wantIDs []string
	for _, c := range codes {
		wantPairs = append(wantPairs, c.code+" "+c.id)
		wantIDs = append(wantIDs, c.id)
	}
	tmp := t.TempDir()
	cmd := exec.Command("go", "run", "./internal/currency/seedgen", "-out", tmp)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seedgen: %v\n%s", err, out)
	}
	for _, engine := range []string{"sqlite", "pgsql"} {
		committed, err := os.ReadFile(filepath.Join(engine, seedVersion+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		for i, b := range committed {
			if b >= 0x80 {
				t.Fatalf("%s: non-ASCII byte at offset %d", engine, i)
			}
		}
		var pairs []string
		for _, m := range seedInsertRe.FindAllSubmatch(committed, -1) {
			pairs = append(pairs, string(m[2])+" "+string(m[1]))
		}
		if strings.Join(pairs, "\n") != strings.Join(wantPairs, "\n") {
			t.Errorf("%s: (code, id) pairs differ from codes.txt", engine)
		}
		hide := seedHideRe.FindSubmatch(committed)
		if hide == nil {
			t.Fatalf("%s: no hide statement", engine)
		}
		var hidden []string
		for _, m := range seedIDRe.FindAllSubmatch(hide[1], -1) {
			hidden = append(hidden, string(m[1]))
		}
		if strings.Join(hidden, " ") != strings.Join(wantIDs, " ") {
			t.Errorf("%s: hide statement ids differ from codes.txt", engine)
		}
		regenerated, err := os.ReadFile(filepath.Join(tmp, engine, seedVersion+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(regenerated, committed) {
			t.Errorf("%s: seedgen output differs from the committed file", engine)
		}
	}
	again := exec.Command("go", "run", "./internal/currency/seedgen", "-out", tmp)
	again.Dir = repoRoot
	if out, err := again.CombinedOutput(); err == nil {
		t.Errorf("seedgen overwrote existing files:\n%s", out)
	}
}

func openBeforeSeed(t *testing.T, name string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:"+name+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < seedVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedSQL(t *testing.T, engine string) string {
	t.Helper()
	for _, f := range map[string][]migrations.File{"sqlite": migrations.SQLite(), "pgsql": migrations.Pgsql()}[engine] {
		if f.Version == seedVersion {
			return f.SQL
		}
	}
	t.Fatalf("%s: no %s migration", engine, seedVersion)
	return ""
}

func TestMigration20261228_FreshDatabase(t *testing.T) {
	db := openBeforeSeed(t, "seed_fresh")
	runThrough(t, db, seedVersion)
	checkSeedFresh(t, db, readSeedCodes(t))
}

func TestMigration20261228_ExistingData(t *testing.T) {
	db := openBeforeSeed(t, "seed_existing")
	checkSeedExisting(t, db, readSeedCodes(t), func(q string) string { return q },
		func() { runThrough(t, db, seedVersion) },
		func() {
			if _, err := db.ExecContext(context.Background(), seedSQL(t, "sqlite")); err != nil {
				t.Fatalf("second run: %v", err)
			}
		})
}

// checkSeedFresh is shared with the PostgreSQL twin (enginecompare tag).
func checkSeedFresh(t *testing.T, db *sql.DB, codes []seedCode) {
	t.Helper()
	ctx := context.Background()
	type row struct {
		id, symbol string
		digits     int
	}
	got := map[string]row{}
	rows, err := db.QueryContext(ctx, `SELECT CAST(id AS TEXT), code, symbol, fraction_digits FROM currencies WHERE user_id IS NULL`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var code string
		var r row
		if err := rows.Scan(&r.id, &code, &r.symbol, &r.digits); err != nil {
			t.Fatal(err)
		}
		if _, dup := got[code]; dup {
			t.Errorf("global %s twice", code)
		}
		got[code] = r
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 173 || len(got) != len(codes) {
		t.Fatalf("%d globals, want 173", len(got))
	}
	for _, c := range codes {
		r, ok := got[c.code]
		if !ok {
			t.Errorf("global %s missing", c.code)
			continue
		}
		if r.id != c.id {
			t.Errorf("%s: id %s, want %s", c.code, r.id, c.id)
		}
		if !utf8.ValidString(r.symbol) {
			t.Errorf("%s: symbol %q is not valid UTF-8", c.code, r.symbol)
		}
		if want := seedSymbol(t, c); r.symbol != want {
			t.Errorf("%s: symbol %q, want %q", c.code, r.symbol, want)
		}
		if r.digits != c.digits {
			t.Errorf("%s: digits %d, want %d", c.code, r.digits, c.digits)
		}
	}
	if got["EUR"].symbol != "€" {
		t.Errorf("EUR symbol %q", got["EUR"].symbol)
	}
	if got["JPY"].digits != 0 {
		t.Errorf("JPY digits %d", got["JPY"].digits)
	}
	if got["BTC"].symbol != "BTC" {
		t.Errorf("BTC symbol %q", got["BTC"].symbol)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM instance_settings`).Scan(&n); err != nil {
		t.Fatalf("instance_settings: %v", err)
	}
	if n != 0 {
		t.Errorf("instance_settings has %d rows", n)
	}
}

// checkSeedExisting is shared with the PostgreSQL twin (enginecompare tag).
func checkSeedExisting(t *testing.T, db *sql.DB, codes []seedCode, rebind func(string) string, migrateSeed, runAgain func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const ts = "'2026-12-01 10:00:00'"
	addUser := func(id, email string) {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, id, id, email)
	}
	byCode := map[string]seedCode{}
	for _, c := range codes {
		byCode[c.code] = c
	}
	// Rows that already hold an id the list gives: a custom one stamped like the
	// seed (AUD's id) and a global with an unlisted code and an older stamp
	// (CAD's id). The seed must neither collide with them nor hide them, so AUD
	// and CAD are not added.
	blockedID := byCode["AUD"].id
	blockedGlobalID := byCode["CAD"].id

	addUser(seedUserA, "seed-a@x.test")
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
		VALUES (?, 'GBP', 'GBP', `+ts+`, NULL, 2, NULL, NULL)`, seedGBPID)
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
		VALUES (?, 'EUR', 'E', `+ts+`, 'My euro', 2, ?, 0.9)`, seedCustomEUR, seedUserA)
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
		VALUES (?, 'XYZ', 'X', '2026-12-20 00:00:00', 'Mine', 2, ?, 1.5)`, blockedID, seedUserA)
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
		VALUES (?, 'QQQ', 'Q', `+ts+`, NULL, 2, NULL, NULL)`, blockedGlobalID)

	migrateSeed()

	counts := func() (currencies, hidden int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM currencies`).Scan(&currencies); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users_hidden_currencies`).Scan(&hidden); err != nil {
			t.Fatal(err)
		}
		return
	}
	c1, h1 := counts()
	runAgain()
	if c2, h2 := counts(); c2 != c1 || h2 != h1 {
		t.Errorf("second run: currencies %d -> %d, hidden %d -> %d", c1, c2, h1, h2)
	}

	globalID := func(code string) string {
		t.Helper()
		var id string
		if err := db.QueryRowContext(ctx, rebind(`SELECT CAST(id AS TEXT) FROM currencies WHERE code = ? AND user_id IS NULL`), code).Scan(&id); err != nil {
			if err == sql.ErrNoRows {
				return ""
			}
			t.Fatal(err)
		}
		return id
	}
	hiddenFor := func(user string) map[string]bool {
		t.Helper()
		rows, err := db.QueryContext(ctx, rebind(`SELECT CAST(currency_id AS TEXT) FROM users_hidden_currencies WHERE user_id = ?`), user)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out[id] = true
		}
		return out
	}

	if id := globalID("GBP"); id != seedGBPID {
		t.Errorf("GBP id %s, want %s", id, seedGBPID)
	}
	for _, c := range []string{"AUD", "CAD"} {
		if id := globalID(c); id != "" {
			t.Errorf("%s inserted as %s although its id was taken", c, id)
		}
	}
	if id := globalID("QQQ"); id != blockedGlobalID {
		t.Errorf("global QQQ id %q, want %s", id, blockedGlobalID)
	}
	var code, owner, rate string
	if err := db.QueryRowContext(ctx, rebind(`SELECT code, CAST(user_id AS TEXT), CAST(rate AS TEXT) FROM currencies WHERE id = ?`), blockedID).Scan(&code, &owner, &rate); err != nil {
		t.Fatal(err)
	}
	if code != "XYZ" || owner != seedUserA || !strings.HasPrefix(rate, "1.5") {
		t.Errorf("custom XYZ changed: code %s owner %s rate %s", code, owner, rate)
	}
	if err := db.QueryRowContext(ctx, rebind(`SELECT CAST(user_id AS TEXT), CAST(rate AS TEXT) FROM currencies WHERE id = ?`), seedCustomEUR).Scan(&owner, &rate); err != nil {
		t.Fatal(err)
	}
	if owner != seedUserA || !strings.HasPrefix(rate, "0.9") {
		t.Errorf("custom EUR changed: owner %s rate %s", owner, rate)
	}
	if id := globalID("EUR"); id != byCode["EUR"].id {
		t.Errorf("global EUR id %q, want %s", id, byCode["EUR"].id)
	}

	hiddenA := hiddenFor(seedUserA)
	want := map[string]bool{}
	for _, c := range codes {
		switch c.code {
		case "USD", "GBP", "AUD", "CAD":
		default:
			want[c.id] = true
		}
	}
	for id := range want {
		if !hiddenA[id] {
			t.Errorf("new global %s not hidden for user A", id)
		}
	}
	for id := range hiddenA {
		if !want[id] {
			t.Errorf("currency %s hidden for user A, want only the new globals", id)
		}
	}

	addUser(seedUserB, "seed-b@x.test")
	if h := hiddenFor(seedUserB); len(h) != 0 {
		t.Errorf("user B created after the seed has %d hidden currencies", len(h))
	}
}
