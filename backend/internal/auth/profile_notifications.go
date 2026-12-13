package auth

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/notify"
)

var notificationChannels = map[harnessv1.NotificationChannel]string{
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY:     "ntfy",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_PUSHOVER: "pushover",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_EMAIL:    "email",
	harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_WEB_PUSH: "web_push",
}

type notificationDevices interface {
	ConfiguredChannels() []string
	VAPIDPublicKey() string
	PushDeviceRegistered(context.Context, uuid.UUID, string) (bool, error)
	RegisterPushDevice(context.Context, uuid.UUID, string, string, string, string) error
	RemovePushDevice(context.Context, uuid.UUID, string) error
}

func (h profileHandler) notificationDevicesFor(ctx context.Context) (notificationDevices, uuid.UUID, error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, uuid.Nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return nil, uuid.Nil, connect.NewError(connect.CodeInternal, errors.New("invalid user identity"))
	}
	devices, _ := h.notifications.(notificationDevices)
	return devices, id, nil
}

func (h profileHandler) GetNotificationCapabilities(ctx context.Context, req *connect.Request[harnessv1.GetNotificationCapabilitiesRequest]) (*connect.Response[harnessv1.GetNotificationCapabilitiesResponse], error) {
	devices, id, err := h.notificationDevicesFor(ctx)
	if err != nil {
		return nil, err
	}
	out := &harnessv1.GetNotificationCapabilitiesResponse{}
	if devices != nil {
		available := devices.ConfiguredChannels()
		for channel, name := range notificationChannels {
			if slices.Contains(available, name) {
				out.AvailableChannels = append(out.AvailableChannels, channel)
			}
		}
		slices.Sort(out.AvailableChannels)
		out.VapidPublicKey = devices.VAPIDPublicKey()
		if endpoint := req.Msg.PushEndpoint; endpoint != "" {
			out.PushDeviceRegistered, err = devices.PushDeviceRegistered(ctx, id, endpoint)
			if err != nil {
				return nil, pushDeviceError(err)
			}
		}
	}
	return connect.NewResponse(out), nil
}

func (h profileHandler) RegisterPushDevice(ctx context.Context, req *connect.Request[harnessv1.RegisterPushDeviceRequest]) (*connect.Response[harnessv1.RegisterPushDeviceResponse], error) {
	devices, id, err := h.notificationDevicesFor(ctx)
	if err != nil {
		return nil, err
	}
	if devices == nil {
		return nil, pushDeviceError(notify.ErrPushUnavailable)
	}
	msg := req.Msg
	if err := devices.RegisterPushDevice(ctx, id, msg.Endpoint, msg.P256Dh, msg.Auth, msg.VapidPublicKey); err != nil {
		return nil, pushDeviceError(err)
	}
	return connect.NewResponse(&harnessv1.RegisterPushDeviceResponse{}), nil
}

func (h profileHandler) RemovePushDevice(ctx context.Context, req *connect.Request[harnessv1.RemovePushDeviceRequest]) (*connect.Response[harnessv1.RemovePushDeviceResponse], error) {
	devices, id, err := h.notificationDevicesFor(ctx)
	if err != nil {
		return nil, err
	}
	if devices == nil {
		return nil, pushDeviceError(notify.ErrPushUnavailable)
	}
	if err := devices.RemovePushDevice(ctx, id, req.Msg.Endpoint); err != nil {
		return nil, pushDeviceError(err)
	}
	return connect.NewResponse(&harnessv1.RemovePushDeviceResponse{}), nil
}

func pushDeviceError(err error) error {
	switch {
	case errors.Is(err, notify.ErrInvalidPushDevice):
		return connect.NewError(connect.CodeInvalidArgument, notify.ErrInvalidPushDevice)
	case errors.Is(err, notify.ErrPushDeviceInUse):
		return connect.NewError(connect.CodeAlreadyExists, notify.ErrPushDeviceInUse)
	case errors.Is(err, notify.ErrPushUnavailable):
		return connect.NewError(connect.CodeUnavailable, notify.ErrPushUnavailable)
	default:
		return connect.NewError(connect.CodeInternal, errors.New("push device request failed"))
	}
}
