package auth

import "slices"

type Permission string

const (
	InviteOfficers       Permission = "invite_officers"
	EditOfficers         Permission = "edit_officers"
	DeactivateAccounts   Permission = "deactivate_accounts"
	ManageTeams          Permission = "manage_teams"
	OrganizationSettings Permission = "organization_settings"
	ApprovePurchases     Permission = "approve_purchases"
	ManageLaunchpad      Permission = "manage_launchpad"
	AuditLogAndTokens    Permission = "audit_log_and_tokens"
	ManageConnections    Permission = "manage_connections"
	ApproveSignInChanges Permission = "approve_sign_in_changes"
	Admin                Permission = "admin"
	HandlesDesign        Permission = "handles_design"
)

func Permissions() []Permission {
	return []Permission{InviteOfficers, EditOfficers, DeactivateAccounts, ManageTeams,
		OrganizationSettings, ApprovePurchases, ManageLaunchpad, AuditLogAndTokens,
		ManageConnections, ApproveSignInChanges, Admin, HandlesDesign}
}

func (p Permission) Valid() bool { return slices.Contains(Permissions(), p) }
