package model

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// EBridgeProviderPrefix marks a connection made over the Econumo bridge
// protocol (docs/econumo-bridges.md); "bridge:" stays today's SimpleFIN-shaped
// bridges.
const EBridgeProviderPrefix = "ebridge:"

var ebridgeServiceIDRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

type EBridge struct {
	ID, Name, Address, Secret string
	// AnswerKeySeen: the bridge once published a key for encrypted answers,
	// so a readable password is never sent to it again.
	AnswerKeySeen bool
	// UpdatedAt changes only when the operator adds the bridge again, which is
	// what allows it to go without a key from then on.
	UpdatedAt time.Time
}

type EBridgeService struct {
	ID, Name   string
	Aliases    []string
	Countries  []string
	Logo       string
	Background bool
	MaxDays    int
	Banks      []string
	BankSearch bool
	BanksURL   string
	SignupURL  string
	// NeedsNewer: the service names a protocol feature this Econumo lacks.
	NeedsNewer bool
}

type EBridgeBank struct {
	Name, Logo string
}

func EBridgeProvider(bridgeID, serviceID string) string {
	return EBridgeProviderPrefix + bridgeID + ":" + serviceID
}

func EBridgeProviderIDs(provider string) (bridgeID, serviceID string, ok bool) {
	rest, found := strings.CutPrefix(provider, EBridgeProviderPrefix)
	if !found {
		return "", "", false
	}
	bridgeID, serviceID, found = strings.Cut(rest, ":")
	if !found || !ValidImportBridgeID(bridgeID) || !ValidEBridgeServiceID(serviceID) {
		return "", "", false
	}
	return bridgeID, serviceID, true
}

// EBridgeConnectionID is what a bridge gets as connection_id. Raising the
// number ends every copy of the connection made before.
func (s *ImportSource) EBridgeConnectionID() string {
	return s.ID.String() + "." + strconv.FormatInt(s.ConnectionNumber, 10)
}

func ValidEBridgeServiceID(id string) bool {
	return ebridgeServiceIDRe.MatchString(id)
}

const (
	EBridgeErrorSignInAgain = "sign_in_again"
	EBridgeErrorNeedsUser   = "needs_user"
	EBridgeErrorTryLater    = "try_later"
	EBridgeErrorUnsupported = "unsupported"
)

// EBridgeQuestion is what a bridge asks the user, already checked: every text
// is plain, the image is a PNG or JPEG data URL and the link is https.
type EBridgeQuestion struct {
	ID     string         `json:"id"`
	Title  string         `json:"title"`
	Text   string         `json:"text"`
	Error  string         `json:"error"`
	Fields []EBridgeField `json:"fields"`
	OK     bool           `json:"ok"`
	Image  string         `json:"image"`
	Resend bool           `json:"resend"`
	Link   *EBridgeLink   `json:"link"`
}

type EBridgeField struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Label   string          `json:"label"`
	Hint    string          `json:"hint"`
	Options []EBridgeOption `json:"options"`
}

type EBridgeOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type EBridgeLink struct {
	URL     string `json:"url"`
	Returns bool   `json:"returns"`
}
