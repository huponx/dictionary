// Package audit says which calls of the dictionary API are audit events: exports, deletions, categories and the
// settings and quotas an administrator changes. Looking a word up or saving one is not audited (too frequent, no
// risk).
package audit

import (
	"github.com/huponx/gocommon/auditclient"
	auditv1 "github.com/huponx/protogen/go/audit/v1"
)

const (
	info     = auditv1.Severity_SEVERITY_INFO
	warn     = auditv1.Severity_SEVERITY_WARN
	critical = auditv1.Severity_SEVERITY_CRITICAL

	vInternal  = auditv1.Visibility_VISIBILITY_INTERNAL
	vWorkspace = auditv1.Visibility_VISIBILITY_WORKSPACE
	vSelf      = auditv1.Visibility_VISIBILITY_SELF

	svc = "/dictionary.v1.DictionaryService/"
)

// Rules are the audited calls (see the package comment).
var Rules = auditclient.Rules{
	svc + "DeleteSavedWord": {Category: "dictionary", Action: "dictionary.word_deleted", Severity: info, Visibility: vSelf,
		Metadata: auditclient.MetaOf("group", "group"), SuccessOnly: true},
	svc + "ExportAnki": {Category: "dictionary", Action: "dictionary.deck_exported", Severity: info, Visibility: vSelf,
		Metadata: auditclient.MetaOf("scope", "scope", "word_count", "resp.word_count"), SuccessOnly: true},
	svc + "CreateDeckLink": {Category: "dictionary", Action: "dictionary.deck_link_created", Severity: info, Visibility: vSelf,
		Metadata: auditclient.MetaOf("scope", "scope"), SuccessOnly: true},
	svc + "StartExport": {Category: "dictionary", Action: "dictionary.export_started", Severity: info, Visibility: vSelf,
		Target:   auditclient.TargetOf("export", "resp.job.id"),
		Metadata: auditclient.MetaOf("scope", "scope"), SuccessOnly: true},
	svc + "CancelExport": {Category: "dictionary", Action: "dictionary.export_cancelled", Severity: info, Visibility: vSelf,
		Target: auditclient.TargetOf("export", "id"), SuccessOnly: true},
	svc + "CreateCategory": {Category: "dictionary", Action: "dictionary.category_created", Severity: info, Visibility: vSelf,
		Target: auditclient.TargetOf("category", "resp.category.id"), SuccessOnly: true},
	svc + "RenameCategory": {Category: "dictionary", Action: "dictionary.category_renamed", Severity: info, Visibility: vSelf,
		Target: auditclient.TargetOf("category", "id"), SuccessOnly: true},
	svc + "DeleteCategory": {Category: "dictionary", Action: "dictionary.category_deleted", Severity: warn, Visibility: vSelf,
		Target: auditclient.TargetOf("category", "id"), SuccessOnly: true},
	svc + "RemoveExportedWords": {Category: "dictionary", Action: "dictionary.exported_words_removed", Severity: warn, Visibility: vSelf, SuccessOnly: true},
	svc + "UpdateSettings":      {Category: "dictionary", Action: "dictionary.settings_changed", Severity: critical, Visibility: vInternal},
	svc + "SetUserQuota": {Category: "dictionary", Action: "dictionary.user_quota_changed", Severity: critical, Visibility: vInternal,
		Target: auditclient.TargetOf("user", "user_id")},
	svc + "RecalculateUserStorage": {Category: "dictionary", Action: "dictionary.user_storage_recalculated", Severity: warn, Visibility: vInternal,
		Target: auditclient.TargetOf("user", "user_id")},
	svc + "RunCleanup": {Category: "dictionary", Action: "dictionary.cleanup_run", Severity: warn, Visibility: vInternal,
		Metadata: auditclient.MetaOf("force", "force")},
}
