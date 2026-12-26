package ui

import (
	"context"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// The labels are the ones of the schema, as Android shows them.
var (
	nodeSettingsTAKTeamOptions = []nodeSettingsInt32Option{
		{Label: "Default (Cyan)", Value: int32(generated.Team_Unspecifed_Color)},
		{Label: "White", Value: int32(generated.Team_White)},
		{Label: "Yellow", Value: int32(generated.Team_Yellow)},
		{Label: "Orange", Value: int32(generated.Team_Orange)},
		{Label: "Magenta", Value: int32(generated.Team_Magenta)},
		{Label: "Red", Value: int32(generated.Team_Red)},
		{Label: "Maroon", Value: int32(generated.Team_Maroon)},
		{Label: "Purple", Value: int32(generated.Team_Purple)},
		{Label: "Dark Blue", Value: int32(generated.Team_Dark_Blue)},
		{Label: "Blue", Value: int32(generated.Team_Blue)},
		{Label: "Cyan", Value: int32(generated.Team_Cyan)},
		{Label: "Teal", Value: int32(generated.Team_Teal)},
		{Label: "Green", Value: int32(generated.Team_Green)},
		{Label: "Dark Green", Value: int32(generated.Team_Dark_Green)},
		{Label: "Brown", Value: int32(generated.Team_Brown)},
	}
	nodeSettingsTAKRoleOptions = []nodeSettingsInt32Option{
		{Label: "Default (Team Member)", Value: int32(generated.MemberRole_Unspecifed)},
		{Label: "Team Member", Value: int32(generated.MemberRole_TeamMember)},
		{Label: "Team Lead", Value: int32(generated.MemberRole_TeamLead)},
		{Label: "HQ", Value: int32(generated.MemberRole_HQ)},
		{Label: "Sniper", Value: int32(generated.MemberRole_Sniper)},
		{Label: "Medic", Value: int32(generated.MemberRole_Medic)},
		{Label: "Forward Observer", Value: int32(generated.MemberRole_ForwardObserver)},
		{Label: "RTO", Value: int32(generated.MemberRole_RTO)},
		{Label: "K9", Value: int32(generated.MemberRole_K9)},
	}
)

func newNodeTAKSettingsPage(dep RuntimeDependencies, saveGate *nodeSettingsSaveGate) (fyne.CanvasObject, func()) {
	return newManagedNodeSettingsPage(
		dep, saveGate, "module.tak", "Loading TAK settings…", "TAK settings loaded.",
		func(ctx context.Context, target app.NodeSettingsTarget) (app.NodeTAKSettings, error) {
			return dep.Actions.NodeSettings.LoadTAKSettings(ctx, target)
		},
		func(ctx context.Context, target app.NodeSettingsTarget, settings app.NodeTAKSettings) error {
			return dep.Actions.NodeSettings.SaveTAKSettings(ctx, target, settings)
		},
		func(v app.NodeTAKSettings) app.NodeTAKSettings { return v },
		func(v app.NodeTAKSettings) string { return fmt.Sprintf("%s|%d|%d", v.NodeID, v.Team, v.Role) },
		buildNodeTAKSettingsForm,
	)
}

func buildNodeTAKSettingsForm(onChanged func()) nodeManagedSettingsForm[app.NodeTAKSettings] {
	nodeID := widget.NewLabel("unknown")
	nodeID.TextStyle = fyne.TextStyle{Monospace: true}
	team := widget.NewSelect(nil, nil)
	team.OnChanged = func(string) { onChanged() }
	role := widget.NewSelect(nil, nil)
	role.OnChanged = func(string) { onChanged() }
	form := widget.NewForm(
		widget.NewFormItem("Node ID", nodeID),
		widget.NewFormItem("Team", team),
		widget.NewFormItem("Role", role),
	)

	return nodeManagedSettingsForm[app.NodeTAKSettings]{
		content: form,
		set: func(v app.NodeTAKSettings) {
			nodeID.SetText(orUnknown(v.NodeID))
			nodeSettingsSetInt32Select(team, nodeSettingsTAKTeamOptions, v.Team, nodeSettingsCustomInt32Label)
			nodeSettingsSetInt32Select(role, nodeSettingsTAKRoleOptions, v.Role, nodeSettingsCustomInt32Label)
		},
		read: func(base app.NodeTAKSettings, target app.NodeSettingsTarget) (app.NodeTAKSettings, error) {
			base.NodeID = strings.TrimSpace(target.NodeID)
			var err error
			base.Team, err = nodeSettingsParseInt32SelectLabel("team", team.Selected, nodeSettingsTAKTeamOptions)
			if err != nil {
				return app.NodeTAKSettings{}, fieldParseError("team", err)
			}
			base.Role, err = nodeSettingsParseInt32SelectLabel("role", role.Selected, nodeSettingsTAKRoleOptions)
			if err != nil {
				return app.NodeTAKSettings{}, fieldParseError("role", err)
			}

			return base, nil
		},
		setSaving: disableWidgets(team, role),
	}
}
