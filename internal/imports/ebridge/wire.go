package ebridge

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/jpeg" // the two formats a bridge may send
	_ "image/png"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/sfdoc"
	"github.com/econumo/econumo/internal/model"
)

const (
	maxServiceCount    = 5_000
	maxServiceBanks    = 20_000
	maxFoundBanks      = 50
	maxAliases         = 50
	maxNameRunes       = 100
	maxBankNameRunes   = 200
	maxHistoryDays     = 400
	maxLogoBytes       = 32 << 10
	maxLogoSide        = 1024
	maxImageBytes      = 512 << 10
	maxImageSide       = 4096
	maxURLBytes        = 8 << 10
	maxTextRunes       = 2_000
	maxLabelRunes      = 200
	maxFields          = 8
	maxOptions         = 50
	maxConnectionBytes = 1 << 20
	maxTicketBytes     = 16 << 10
	maxAccountIDBytes  = 255
	maxWarnings        = 50
	maxWarningRunes    = 300
	maxRetryAfter      = 24 * 60 * 60
	// minStateChars is 128 bits in base64url.
	minStateChars = 22
)

var countryRe = regexp.MustCompile(`^[A-Z]{2}$`)

type ServiceList struct {
	AnswerKey string
	// KeyInvalid: the bridge sent a key nobody can use. That is not the same
	// as sending none, which would allow readable answers.
	KeyInvalid bool
	Services   []model.EBridgeService
}

// plain keeps what may be shown as text: no control characters, and no
// direction marks that would make a text read as something else.
func plain(s string, lines bool) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && lines:
			return r
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0x200E, r == 0x200F, r == utf8.RuneError:
			return -1
		}
		return r
	}, s))
}

func cut(s string, runes int) string {
	if utf8.RuneCountInString(s) <= runes {
		return s
	}
	return string([]rune(s)[:runes])
}

func dataImage(s string, maxBytes, maxSide int) string {
	kind, encoded, ok := strings.Cut(s, ";base64,")
	if !ok || (kind != "data:image/png" && kind != "data:image/jpeg") || len(encoded) > base64.StdEncoding.EncodedLen(maxBytes) {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) > maxBytes {
		return ""
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || "data:image/"+format != kind || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide {
		return ""
	}
	return kind + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

// httpsURL refuses a user part: "https://city.example@evil.example" reads as
// the wrong site.
func httpsURL(s string) *url.URL {
	if s == "" || len(s) > maxURLBytes {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}

func pageURL(s string) string {
	if u := httpsURL(s); u != nil {
		return u.String()
	}
	return ""
}

// validAnswerKey also refuses the few points every private key turns into the
// same shared secret.
func validAnswerKey(s string) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(raw) != 32 {
		return false
	}
	pub, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return false
	}
	probe, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return false
	}
	_, err = probe.ECDH(pub)
	return err == nil
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

func readServices(body []byte) (ServiceList, error) {
	var doc struct {
		AnswerKey json.RawMessage    `json:"answer_key"`
		Services  *[]json.RawMessage `json:"services"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Services == nil {
		return ServiceList{}, ErrBridgeAnswer
	}
	var out ServiceList
	if !isNull(doc.AnswerKey) && string(doc.AnswerKey) != `""` {
		var key string
		if json.Unmarshal(doc.AnswerKey, &key) == nil && validAnswerKey(key) {
			out.AnswerKey = key
		} else {
			out.KeyInvalid = true
		}
	}
	seen := map[string]bool{}
	for _, raw := range *doc.Services {
		s, ok := readService(raw)
		if !ok || seen[s.ID] {
			continue
		}
		if len(out.Services) == maxServiceCount {
			break
		}
		seen[s.ID] = true
		out.Services = append(out.Services, s)
	}
	return out, nil
}

func readService(raw json.RawMessage) (model.EBridgeService, bool) {
	var w struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Aliases    []string `json:"aliases"`
		Countries  []string `json:"countries"`
		Logo       string   `json:"logo"`
		Background bool     `json:"background"`
		MaxDays    int      `json:"max_days"`
		Needs      []string `json:"needs"`
		Banks      []string `json:"banks"`
		BankSearch bool     `json:"bank_search"`
		BanksURL   string   `json:"banks_url"`
		SignupURL  string   `json:"signup_url"`
	}
	if json.Unmarshal(raw, &w) != nil || !model.ValidEBridgeServiceID(w.ID) {
		return model.EBridgeService{}, false
	}
	s := model.EBridgeService{
		ID: w.ID, Name: cut(plain(w.Name, false), maxNameRunes), Logo: dataImage(w.Logo, maxLogoBytes, maxLogoSide),
		Background: w.Background, MaxDays: w.MaxDays, BankSearch: w.BankSearch,
		BanksURL: pageURL(w.BanksURL), SignupURL: pageURL(w.SignupURL), NeedsNewer: len(w.Needs) > 0,
	}
	if s.Name == "" {
		return model.EBridgeService{}, false
	}
	if s.MaxDays < 1 || s.MaxDays > maxHistoryDays {
		s.MaxDays = maxHistoryDays
	}
	s.Aliases = names(w.Aliases, maxAliases, maxNameRunes)
	s.Banks = names(w.Banks, maxServiceBanks, maxBankNameRunes)
	for _, c := range w.Countries {
		if c = strings.ToUpper(c); countryRe.MatchString(c) && !slices.Contains(s.Countries, c) {
			s.Countries = append(s.Countries, c)
		}
	}
	return s, true
}

// names leaves out a name that differs from an earlier one only in case.
func names(in []string, count, runes int) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range in {
		if len(out) == count {
			break
		}
		if n = cut(plain(n, false), runes); n != "" && !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			out = append(out, n)
		}
	}
	return out
}

func readBanks(body []byte) []model.EBridgeBank {
	var doc struct {
		Banks []struct {
			Name string `json:"name"`
			Logo string `json:"logo"`
		} `json:"banks"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var out []model.EBridgeBank
	for _, b := range doc.Banks {
		if len(out) == maxFoundBanks {
			break
		}
		if name := cut(plain(b.Name, false), maxBankNameRunes); name != "" {
			out = append(out, model.EBridgeBank{Name: name, Logo: dataImage(b.Logo, maxLogoBytes, maxLogoSide)})
		}
	}
	return out
}

func tryLater(problem string) imports.EBridgeAnswer {
	return imports.EBridgeAnswer{Error: model.EBridgeErrorTryLater, Problem: problem}
}

// noAnswer is a try_later of Econumo's own: the bridge may still have the
// session open.
func noAnswer(problem string) imports.EBridgeAnswer {
	a := tryLater(problem)
	a.NoAnswer = true
	return a
}

// readTicket: an unusable ticket is dropped alone, since the connection still
// works without it.
func readTicket(raw json.RawMessage) (ticket, problem string) {
	if isNull(raw) {
		return "", ""
	}
	if json.Unmarshal(raw, &ticket) != nil {
		return "", "the disconnect_ticket is not a text"
	}
	if len(ticket) > maxTicketBytes {
		return "", "the disconnect_ticket is over 16 KiB"
	}
	return ticket, ""
}

func readAnswer(body []byte, holds bool) imports.EBridgeAnswer {
	var doc struct {
		Accounts   json.RawMessage `json:"accounts"`
		Ask        json.RawMessage `json:"ask"`
		Error      string          `json:"error"`
		RetryAfter json.Number     `json:"retry_after"`
		FetchedAt  json.Number     `json:"fetched_at"`
		Connection string          `json:"connection"`
		Ticket     json.RawMessage `json:"disconnect_ticket"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return tryLater("the answer is not the JSON of the guide")
	}
	ticket, ticketProblem := readTicket(doc.Ticket)
	if len(doc.Connection) > maxConnectionBytes {
		a := tryLater("the connection is over 1 MiB (C4)")
		a.Ticket = ticket // something may be open at the bank already
		return a
	}
	out := func() imports.EBridgeAnswer {
		kinds := 0
		for _, present := range []bool{!isNull(doc.Accounts), !isNull(doc.Ask), doc.Error != ""} {
			if present {
				kinds++
			}
		}
		if kinds != 1 {
			return tryLater("the answer is not exactly one of accounts, ask and error")
		}
		switch {
		case !isNull(doc.Ask):
			q, problem := readQuestion(doc.Ask)
			if problem != "" {
				return tryLater(problem)
			}
			return imports.EBridgeAnswer{Ask: q}
		case !isNull(doc.Accounts):
			return readAccounts(body, holds)
		}
		switch doc.Error {
		case model.EBridgeErrorSignInAgain, model.EBridgeErrorNeedsUser, model.EBridgeErrorUnsupported:
			return imports.EBridgeAnswer{Error: doc.Error}
		}
		retry, _ := doc.RetryAfter.Int64()
		return imports.EBridgeAnswer{Error: model.EBridgeErrorTryLater, RetryAfter: int(min(max(retry, 0), maxRetryAfter))}
	}()
	out.Connection, out.Ticket = doc.Connection, ticket
	if out.Problem == "" {
		out.Problem = ticketProblem
	}
	if n, err := doc.FetchedAt.Int64(); err == nil && n > 0 {
		if at := time.Unix(n, 0).UTC(); !at.After(time.Now()) {
			out.FetchedAt = at
		}
	}
	return out
}

func readAccounts(body []byte, holds bool) imports.EBridgeAnswer {
	res, err := sfdoc.Read(bytes.NewReader(body), holds)
	if err != nil {
		return tryLater("the accounts are not the JSON of the guide")
	}
	seen := map[string]bool{}
	for i, a := range res.Accounts {
		res.Accounts[i].OrgName = cut(plain(a.OrgName, false), maxNameRunes)
		key := strings.ToLower(a.ID)
		if a.ID == "" || len(a.ID) > maxAccountIDBytes || a.ID != plain(a.ID, false) {
			return tryLater("an account id is empty, too long or has spaces around it (A1)")
		}
		if seen[key] {
			return tryLater("two accounts have the same id (A1)")
		}
		seen[key] = true
	}
	for i, w := range res.Warnings {
		if i == maxWarnings {
			res.Warnings = res.Warnings[:maxWarnings]
			break
		}
		res.Warnings[i] = cut(plain(w, false), maxWarningRunes)
	}
	return imports.EBridgeAnswer{Accounts: res}
}

func readQuestion(raw json.RawMessage) (*model.EBridgeQuestion, string) {
	var w struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Text   string `json:"text"`
		Error  string `json:"error"`
		Fields []struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Label   string `json:"label"`
			Hint    string `json:"hint"`
			Options []struct {
				Value string `json:"value"`
				Label string `json:"label"`
			} `json:"options"`
		} `json:"fields"`
		OK     bool   `json:"ok"`
		Image  string `json:"image"`
		Resend bool   `json:"resend"`
		Link   *struct {
			URL     string `json:"url"`
			Returns bool   `json:"returns"`
		} `json:"link"`
	}
	if json.Unmarshal(raw, &w) != nil {
		return nil, "the question is not the JSON of the guide"
	}
	if !model.ValidEBridgeWireID(w.ID) {
		return nil, "the question has no usable id"
	}
	q := &model.EBridgeQuestion{
		ID: w.ID, Title: plain(w.Title, false), Text: plain(w.Text, true), Fields: []model.EBridgeField{}, OK: w.OK,
		Resend: w.Resend && len(w.Fields) > 0,
	}
	if q.Text == "" || utf8.RuneCountInString(q.Text) > maxTextRunes || utf8.RuneCountInString(q.Title) > maxNameRunes {
		return nil, "the question has no text, or a text or title over the limit"
	}
	if w.Error == "wrong_answer" || w.Error == "code_expired" {
		q.Error = w.Error
	}
	kinds := 0
	for _, present := range []bool{len(w.Fields) > 0, w.OK, w.Link != nil && w.Link.Returns} {
		if present {
			kinds++
		}
	}
	if kinds > 1 {
		return nil, "the question mixes fields, ok and a returning link"
	}
	if w.Image != "" {
		if q.Image = dataImage(w.Image, maxImageBytes, maxImageSide); q.Image == "" {
			return nil, "the question's image is not a PNG or JPEG within the limits"
		}
	}
	if w.Link != nil {
		u := httpsURL(w.Link.URL)
		if u == nil {
			return nil, "the question's link is not https (Q6)"
		}
		if w.Link.Returns && len(u.Query().Get("state")) < minStateChars {
			return nil, "the question's link has no state of 128 bits (Q5)"
		}
		q.Link = &model.EBridgeLink{URL: u.String(), Returns: w.Link.Returns}
	}
	if len(w.Fields) > maxFields {
		return nil, "the question has more than 8 fields"
	}
	seen := map[string]bool{"resend": true, "callback_url": true}
	for _, f := range w.Fields {
		if !model.ValidEBridgeWireID(f.ID) || seen[f.ID] {
			return nil, "a field's id is unusable, taken or repeated"
		}
		seen[f.ID] = true
		field := model.EBridgeField{ID: f.ID, Type: f.Type, Label: plain(f.Label, false), Hint: plain(f.Hint, false), Options: []model.EBridgeOption{}}
		if field.Label == "" || utf8.RuneCountInString(field.Label) > maxLabelRunes || utf8.RuneCountInString(field.Hint) > maxLabelRunes {
			return nil, "a field has no label, or a label or hint over the limit"
		}
		switch f.Type {
		case "password", "code", "date":
		case "choice":
			if len(f.Options) == 0 || len(f.Options) > maxOptions {
				return nil, "a choice has no options, or more than 50"
			}
			for _, o := range f.Options {
				label := cut(plain(o.Label, false), maxLabelRunes)
				if o.Value == "" || len(o.Value) > maxAccountIDBytes || label == "" {
					return nil, "an option has no value or label"
				}
				field.Options = append(field.Options, model.EBridgeOption{Value: o.Value, Label: label})
			}
		default:
			field.Type = "text"
		}
		q.Fields = append(q.Fields, field)
	}
	return q, ""
}
