package service

import "unicode/utf8"

// maxAuditReasonBytes caps the reason copied into audit metadata so the entry
// stays well under platform-audit's 8 KiB metadata limit. The stored reason
// (override row, history) is never changed (D-037).
const maxAuditReasonBytes = 2048

// putAuditReason sets metadata["reason"]; a reason longer than
// maxAuditReasonBytes is cut on a UTF-8 boundary and marked with
// reason_truncated=true and reason_length=<original byte length>.
func putAuditReason(meta map[string]any, reason string) {
	if len(reason) <= maxAuditReasonBytes {
		meta["reason"] = reason
		return
	}
	cut := maxAuditReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	meta["reason"] = reason[:cut]
	meta["reason_truncated"] = true
	meta["reason_length"] = len(reason)
}
