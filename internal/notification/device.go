package notification

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// maxPushDevices is counted after a replaced device is removed.
const maxPushDevices = 10

func deviceSessionRequired() error {
	return &errs.ValidationError{Msg: "Turn this on in the Econumo app you are signed in to.", MsgCode: errs.CodeNotificationDeviceSessionRequired}
}

func pushUnavailable() error {
	return &errs.ValidationError{Msg: "Push notifications are not available on this server.", MsgCode: errs.CodeNotificationPushUnavailable}
}

// deviceStorageErr keeps a storage error in the chain but not its text: the
// access log records the text, and driver text can quote a submitted
// endpoint or key.
type deviceStorageErr struct{ err error }

func (e deviceStorageErr) Error() string {
	return fmt.Sprintf("notification device storage: %T", e.err)
}
func (e deviceStorageErr) Unwrap() error { return e.err }

func deviceStorageError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errs.AsValidation(err); ok {
		return err
	}
	return deviceStorageErr{err: err}
}

// errEndpointTaken rolls the enrolment back when another user's insert won
// the endpoint after the lookup.
var errEndpointTaken = errors.New("push endpoint taken")

func (s *Service) pushOffered() bool { return s.pushKey != nil }

// pushNeedsRepair: a device the server cannot send to until the browser
// subscribes it again.
func pushNeedsRepair(d model.DestinationData) bool {
	return d.Failures >= pushRepairFailures || d.P256dh == "" || d.Auth == ""
}

type deviceSubscription struct {
	endpoint string
	p256dh   string
	auth     string
	label    string
	replaces *vo.Id
}

// validateDevice reports every field error at once. The keys are stored
// re-encoded, so a padded copy of the same subscription is the same one.
func validateDevice(req model.AddChannelDeviceRequest) (deviceSubscription, error) {
	fields := req.ValidateShape()
	sub := deviceSubscription{label: req.TrimmedLabel()}
	if req.Subscription.Endpoint != "" && len(req.Subscription.Endpoint) <= model.MaxPushEndpointBytes {
		endpoint, err := webpush.NormalizeEndpoint(req.Subscription.Endpoint)
		if err != nil {
			fields = append(fields, errs.FieldError{Key: "subscription", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
		}
		sub.endpoint = endpoint
	}
	if req.Subscription.Keys.P256dh != "" && req.Subscription.Keys.Auth != "" {
		pub, auth, err := webpush.ParseSubscriptionKeys(req.Subscription.Keys.P256dh, req.Subscription.Keys.Auth)
		if err != nil {
			fields = append(fields, errs.FieldError{Key: "subscription.keys", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
		} else {
			sub.p256dh = base64.RawURLEncoding.EncodeToString(pub.Bytes())
			sub.auth = base64.RawURLEncoding.EncodeToString(auth)
		}
	}
	if req.Replaces != "" {
		id, err := vo.ParseId(req.Replaces)
		if err != nil {
			fields = append(fields, errs.FieldError{Key: "replaces", Message: "This value is not a valid UUID.", Code: errs.CodeInvalidUUID})
		} else {
			sub.replaces = &id
		}
	}
	if len(fields) > 0 {
		return deviceSubscription{}, errs.NewValidation("Validation failed", fields...)
	}
	return sub, nil
}

// AddChannelDevice enrolls the browser subscription as a push device of the
// caller's session. It is idempotent by endpoint: the same subscription sent
// again answers ok with the device it made, so a client recovers a lost
// answer by sending it again.
func (s *Service) AddChannelDevice(ctx context.Context, userID, tokenID vo.Id, req model.AddChannelDeviceRequest) (*model.AddChannelDeviceResult, error) {
	sub, err := validateDevice(req)
	if err != nil {
		return nil, err
	}
	if !s.pushOffered() {
		return nil, pushUnavailable()
	}
	res, err := s.addDevice(ctx, userID, tokenID, req.PublicKey, sub)
	if err != nil {
		return nil, deviceStorageError(err)
	}
	return res, nil
}

func (s *Service) addDevice(ctx context.Context, userID, tokenID vo.Id, publicKey string, sub deviceSubscription) (*model.AddChannelDeviceResult, error) {
	var result *model.AddChannelDeviceResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		result = nil
		if _, err := s.lockedSessionGeneration(ctx, userID, tokenID, deviceSessionRequired); err != nil {
			return err
		}
		if publicKey != webpush.PublicKeyB64(s.pushKey) {
			result = &model.AddChannelDeviceResult{Result: model.AddDeviceKeyChanged}
			return nil
		}
		existing, err := s.destinations.PushDestinationByAddress(ctx, sub.endpoint)
		if err != nil {
			return err
		}
		own := existing != nil && existing.UserID.Equal(userID)
		// A row of the caller for this endpoint means an earlier attempt of
		// this enrolment committed, replaced device included.
		if sub.replaces != nil && !own {
			gone, err := s.replacedGone(ctx, userID, *sub.replaces)
			if err != nil {
				return err
			}
			if gone {
				result = &model.AddChannelDeviceResult{Result: model.AddDeviceReplacedGone}
				return nil
			}
		}
		if existing != nil && !own {
			result = &model.AddChannelDeviceResult{Result: model.AddDeviceTaken}
			return nil
		}
		data := model.DestinationData{P256dh: sub.p256dh, Auth: sub.auth, SessionID: tokenID.String()}
		if own && !existing.Corrupt && existing.SenderInstanceID == s.pushInstance && sameBinding(existing.Data, data) {
			kept, err := s.keepDevice(ctx, existing.ID, data, sub.label)
			if err != nil {
				return err
			}
			if kept {
				reqctx.SetIdempotencyResource(ctx, existing.ID.String())
				result = okDevice(existing.ID, sub.label, existing.ConnectedAt)
				return nil
			}
		}
		if own {
			if err := s.destinations.RemoveDestinationOfUser(ctx, userID, model.ProviderWebPush, existing.ID); err != nil {
				return err
			}
		}
		id, now := vo.NewId(), s.clock.Now()
		inserted, err := s.destinations.InsertDestinationIfAbsent(ctx, model.Destination{
			ID: id, UserID: userID, Provider: model.ProviderWebPush, Address: sub.endpoint,
			SenderInstanceID: s.pushInstance, DisplayName: sub.label, Data: data, ConnectedAt: now,
		})
		if err != nil {
			return err
		}
		if !inserted {
			return errEndpointTaken
		}
		if sub.replaces != nil && !sub.replaces.Equal(id) {
			if err := s.destinations.RemoveDestinationOfUser(ctx, userID, model.ProviderWebPush, *sub.replaces); err != nil {
				return err
			}
		}
		if err := s.capDevices(ctx, userID, id); err != nil {
			return err
		}
		reqctx.SetIdempotencyResource(ctx, id.String())
		result = okDevice(id, sub.label, now)
		return nil
	})
	if errors.Is(err, errEndpointTaken) {
		return &model.AddChannelDeviceResult{Result: model.AddDeviceTaken}, nil
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Service) replacedGone(ctx context.Context, userID, id vo.Id) (bool, error) {
	d, err := s.destinations.Destination(ctx, id)
	if err != nil {
		return false, err
	}
	return d == nil || !d.UserID.Equal(userID) || d.Provider != model.ProviderWebPush, nil
}

func sameBinding(a, b model.DestinationData) bool {
	return a.P256dh == b.P256dh && a.Auth == b.Auth && a.SessionID == b.SessionID
}

// keepDevice re-enrolls the same subscription of the same session in place:
// the label is the new one and whatever the sends recorded starts over.
// kept is false when the row no longer carries this binding.
func (s *Service) keepDevice(ctx context.Context, id vo.Id, data model.DestinationData, label string) (bool, error) {
	return s.destinations.UpdateDestinationData(ctx, id, func(cur model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
		if corrupt || !sameBinding(cur, data) {
			return cur, nil, false
		}
		return data, &label, true
	})
}

func (s *Service) capDevices(ctx context.Context, userID, keep vo.Id) error {
	n, err := s.destinations.CountDestinations(ctx, userID, model.ProviderWebPush)
	if err != nil || n <= maxPushDevices {
		return err
	}
	victims, err := s.destinations.OldestDestinations(ctx, userID, model.ProviderWebPush, keep, n-maxPushDevices)
	if err != nil {
		return err
	}
	for _, id := range victims {
		if err := s.destinations.RemoveDestinationOfUser(ctx, userID, model.ProviderWebPush, id); err != nil {
			return err
		}
	}
	return nil
}

func okDevice(id vo.Id, label string, connectedAt time.Time) *model.AddChannelDeviceResult {
	return &model.AddChannelDeviceResult{Result: model.AddDeviceOK, Device: &model.PushDevice{
		ID: id.String(), Label: label, ConnectedAt: connectedAt.UTC().Format(datetime.Layout),
		State: model.PushDeviceActive, ThisSession: true,
	}}
}

// RemoveChannelDevice removes one of the caller's push devices; an id that
// names none of them changes nothing. It takes the user row lock, so it never
// interleaves with an enrolment's replaced-device check and insert.
func (s *Service) RemoveChannelDevice(ctx context.Context, userID vo.Id, req model.RemoveChannelDeviceRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if req.Provider != model.ProviderWebPush {
		return nil, channelUnsupported()
	}
	id, err := vo.ParseId(req.DeviceId)
	if err != nil {
		return &struct{}{}, nil
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		return s.destinations.RemoveDestinationOfUser(ctx, userID, model.ProviderWebPush, id)
	}); err != nil {
		return nil, deviceStorageError(err)
	}
	return &struct{}{}, nil
}

func (s *Service) disconnectDevices(ctx context.Context, userID vo.Id, provider string) error {
	return deviceStorageError(s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		return s.destinations.RemoveDestinationsOfUser(ctx, userID, provider)
	}))
}

// pushChannel is never listed in desktop mode; otherwise it is listed while
// push is offered or the user still has a device, so a device can always be
// removed.
func (s *Service) pushChannel(ctx context.Context, userID, tokenID vo.Id) (any, error) {
	if s.desktop {
		return nil, nil
	}
	dests, err := s.destinations.Destinations(ctx, userID, model.ProviderWebPush)
	if err != nil {
		return nil, deviceStorageError(err)
	}
	if !s.pushOffered() && len(dests) == 0 {
		return nil, nil
	}
	ch := model.WebPushChannel{
		NotificationChannel: model.NotificationChannel{Provider: model.ProviderWebPush, Kind: model.ChannelKindDevice},
		Available:           s.pushOffered(),
		Devices:             make([]model.PushDevice, 0, len(dests)),
	}
	if s.pushOffered() {
		ch.PublicKey = webpush.PublicKeyB64(s.pushKey)
	}
	for _, d := range dests {
		state, err := s.deviceState(ctx, userID, d)
		if err != nil {
			return nil, deviceStorageError(err)
		}
		session, perr := vo.ParseId(d.Data.SessionID)
		ch.Devices = append(ch.Devices, model.PushDevice{
			ID:          d.ID.String(),
			Label:       d.DisplayName,
			ConnectedAt: d.ConnectedAt.UTC().Format(datetime.Layout),
			State:       state,
			ThisSession: perr == nil && session.Equal(tokenID),
		})
	}
	return ch, nil
}

func (s *Service) deviceState(ctx context.Context, userID vo.Id, d model.Destination) (string, error) {
	switch {
	case d.Corrupt || pushNeedsRepair(d.Data) || !s.pushOffered() || d.SenderInstanceID != s.pushInstance:
		return model.PushDeviceRepair, nil
	case d.Data.Expired:
		return model.PushDeviceExpired, nil
	}
	session, err := vo.ParseId(d.Data.SessionID)
	if err != nil {
		return model.PushDeviceSignedOut, nil
	}
	live, err := s.users.PresenterIsLiveSession(ctx, userID, session)
	if err != nil {
		return "", err
	}
	if !live {
		return model.PushDeviceSignedOut, nil
	}
	return model.PushDeviceActive, nil
}
