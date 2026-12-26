package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadUserSettings(ctx context.Context, target NodeSettingsTarget) (NodeUserSettings, error) {
	user, err := s.loadOwner(ctx, target)
	if err != nil {
		return NodeUserSettings{}, err
	}
	if user == nil {
		return NodeUserSettings{}, fmt.Errorf("owner response is empty")
	}

	return NodeUserSettings{
		NodeID:          strings.TrimSpace(target.NodeID),
		LongName:        strings.TrimSpace(user.GetLongName()),
		ShortName:       strings.TrimSpace(user.GetShortName()),
		HamLicensed:     user.GetIsLicensed(),
		IsUnmessageable: user.GetIsUnmessagable(),
	}, nil
}

func (s *NodeSettingsService) SaveUserSettings(ctx context.Context, target NodeSettingsTarget, settings NodeUserSettings) error {
	licensed := settings.HamLicensed
	// Firmware takes only some fields of a User, but which ones may change.
	err := s.saveRead(ctx, target, "set_owner", func(readCtx context.Context, node *nodeLink) (*generated.AdminMessage, error) {
		current, err := s.readOwner(readCtx, node)
		if err != nil {
			return nil, fmt.Errorf("read current settings: %w", err)
		}
		owner := cloneProtoMessage(current)
		owner.Id = strings.TrimSpace(target.NodeID)
		owner.LongName = strings.TrimSpace(settings.LongName)
		owner.ShortName = strings.TrimSpace(settings.ShortName)
		if !settings.HamLicensedUnknown {
			owner.IsLicensed = settings.HamLicensed
		}
		licensed = owner.GetIsLicensed()
		owner.IsUnmessagable = boolPtr(settings.IsUnmessageable)

		return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_SetOwner{SetOwner: owner}}, nil
	})
	if err == nil {
		s.capabilities.RecordOwner(target.NodeID, licensed)
	}

	return err
}
