//go:build linux

package platform

import (
	"context"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// announceIconChange sends the signal of KDE's KIconLoader::emitChange. Running
// KDE programs cache icon lookups and miss a new or replaced file without it.
func announceIconChange() error {
	// The first sync runs before the UI, so a stuck bus must not hold it. The
	// context closes the connection, which also ends Auth and Hello. It doesn't
	// bound dialing, which matters only for a TCP bus address.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()
	if err := conn.Auth(nil); err != nil {
		return fmt.Errorf("authenticate on session bus: %w", err)
	}
	if err := conn.Hello(); err != nil {
		return fmt.Errorf("register on session bus: %w", err)
	}
	// The argument is the icon group, 0 is Desktop; KDE reloads all icons for any
	// group.
	if err := conn.Emit("/KIconLoader", "org.kde.KIconLoader.iconChanged", int32(0)); err != nil {
		return fmt.Errorf("emit iconChanged: %w", err)
	}

	return nil
}
