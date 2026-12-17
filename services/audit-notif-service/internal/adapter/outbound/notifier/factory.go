package notifier

import (
	"fmt"
	"strings"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
)

// NotificationFactory resolves the right NotificationPort adapter by channel (EMAIL, WHATSAPP, etc.).
type NotificationFactory struct {
	adapters map[port.NotificationChannel]port.NotificationPort
}

func NewNotificationFactory(adapters ...port.NotificationPort) *NotificationFactory {
	reg := make(map[port.NotificationChannel]port.NotificationPort, len(adapters))
	for _, a := range adapters {
		if a != nil {
			reg[a.Channel()] = a
		}
	}
	return &NotificationFactory{adapters: reg}
}

func (f *NotificationFactory) ForChannel(ch port.NotificationChannel) (port.NotificationPort, error) {
	norm := port.NotificationChannel(strings.ToUpper(strings.TrimSpace(string(ch))))
	adapter, ok := f.adapters[norm]
	if !ok {
		return nil, fmt.Errorf("%w: %s", port.ErrUnsupportedChannel, ch)
	}
	return adapter, nil
}
