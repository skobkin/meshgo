package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type leavingImportSpy struct {
	*nodeSettingsActionSpy
	err error
}

func (s leavingImportSpy) ImportProfile(
	ctx context.Context,
	_ app.NodeSettingsTarget,
	_ *generated.DeviceProfile,
	_ app.NodeProfileImportOptions,
) error {
	app.ReportSkipped(ctx,
		app.NodeProfileSkip{Section: app.NodeProfileSectionMQTT},
		app.NodeProfileSkip{Section: app.NodeProfileSectionSerial},
		app.NodeProfileSkip{Section: app.NodeProfileSectionMeshBeacon},
	)

	return s.err
}

func TestImportStatusAdvisesTheSettingsPagesAfterASuccessOnly(t *testing.T) {
	for _, failure := range []error{nil, errors.New("no answer")} {
		spy := leavingImportSpy{nodeSettingsActionSpy: &nodeSettingsActionSpy{}, err: failure}
		status, _ := importProfileStatus(spy, app.NodeSettingsTarget{}, &generated.DeviceProfile{},
			app.NodeProfileImportOptions{}, "p.cfg")

		for _, advice := range []string{"set them on the MQTT page", "set them on the Serial page"} {
			if strings.Contains(status, advice) != (failure == nil) {
				t.Errorf("error %v: status %q", failure, status)
			}
		}
		if !strings.Contains(status, "Mesh Beacon") {
			t.Errorf("error %v: status %q", failure, status)
		}
	}
}
