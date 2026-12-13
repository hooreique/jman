package jman

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Resume reasons explain why a session did or did not reuse a checkpoint. They
// are diagnostic only: nothing in the resume decision reads them back.
const (
	reasonResumed            = "resumed"
	reasonFirstStart         = "first-start"
	reasonIdentityChanged    = "identity-changed"
	reasonNoCheckpoint       = "no-checkpoint"
	reasonCheckpointUnread   = "checkpoint-unreadable"
	reasonCheckpointInvalid  = "checkpoint-invalid"
	reasonMetadataMissing    = "jdtls-metadata-missing"
	reasonBuildChangedResume = "build-changed-during-resume"
	reasonRefreshRequested   = "refresh-requested"
)

// workspaceMeta lives next to checkpoint.json. lastStop records why the previous
// session did or did not publish a checkpoint; "running" means it never stopped.
type workspaceMeta struct {
	Components map[string]string `json:"components"`
	LastStop   string            `json:"lastStop"`
}

// rootRecord remembers the latest identity of a project so that a fresh,
// empty workspace directory can be attributed to the component that changed.
type rootRecord struct {
	Identity   string            `json:"identity"`
	Components map[string]string `json:"components"`
}

func shortDigest(v string) string {
	if v == "" {
		return "-"
	}
	return digest([]byte(v))[:12]
}

func readJSON(path string, out any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, out) == nil
}

func writeJSON(dir, name string, v any) {
	if b, err := json.Marshal(v); err == nil {
		_ = writeFileAtomic(dir, name, b)
	}
}

func rootRecordDir() string { return filepath.Join(CacheDir(), "roots") }
func rootRecordName(root string) string {
	return digest([]byte(root))[:24] + ".json"
}

func (s *Session) setResume(resumed bool, reason, detail string) {
	s.mu.Lock()
	s.resumed, s.resumeReason, s.resumeDetail = resumed, reason, detail
	s.mu.Unlock()
}

// setPendingResume makes the next start report reason instead of a generic miss.
// It is used when this session discards itself and immediately restarts.
func (s *Session) setPendingResume(reason, detail string) {
	s.mu.Lock()
	s.pendingResume, s.pendingDetail = reason, detail
	s.mu.Unlock()
}

func describeLastStop(stop string) string {
	switch stop {
	case "running":
		return "previous session never stopped cleanly (daemon killed or crashed)"
	case "saved":
		return "previous session saved a checkpoint but the file is gone (removed externally)"
	}
	return "previous session ended with: " + stop
}

func diffComponents(old, cur map[string]string) string {
	var keys []string
	for k, v := range cur {
		if old[k] != v {
			keys = append(keys, k)
		}
	}
	for k := range old {
		if _, ok := cur[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return "unknown"
	}
	return strings.Join(keys, ",")
}

// finishResume runs right after restoreCheckpoint. restoreCheckpoint only knows
// about the checkpoint file; everything that happened before it (identity
// change, a stop that never published) is attributed here, then the metadata
// for this start is written. existed and prev describe the directory as it was
// before this start touched it.
func (s *Session) finishResume(identity string, components map[string]string, existed bool, prev workspaceMeta, hadMeta bool) {
	s.mu.Lock()
	resumed, reason, detail := s.resumed, s.resumeReason, s.resumeDetail
	pending, pendingDetail := s.pendingResume, s.pendingDetail
	s.pendingResume, s.pendingDetail = "", ""
	s.mu.Unlock()
	var record rootRecord
	hadRecord := readJSON(filepath.Join(rootRecordDir(), rootRecordName(s.root)), &record)
	if reason == reasonNoCheckpoint {
		switch {
		case existed && hadMeta:
			detail = describeLastStop(prev.LastStop)
		case existed:
			detail = "workspace predates stop tracking"
		case !hadRecord:
			reason, detail = reasonFirstStart, "no earlier record for this project (it may predate reason tracking)"
		case record.Identity != identity:
			reason, detail = reasonIdentityChanged, "changed: "+diffComponents(record.Components, components)
		default:
			detail = "workspace directory was removed"
		}
	}
	if pending != "" && !resumed {
		reason = pending
		if detail != "" {
			detail = pendingDetail + "; " + detail
		} else {
			detail = pendingDetail
		}
	}
	s.setResume(resumed, reason, detail)
	s.mu.Lock()
	s.components = components
	s.mu.Unlock()
	writeJSON(s.workspaceDir, "meta.json", workspaceMeta{Components: components, LastStop: "running"})
	if err := os.MkdirAll(rootRecordDir(), 0700); err == nil {
		writeJSON(rootRecordDir(), rootRecordName(s.root), rootRecord{Identity: identity, Components: components})
	}
	// daemon.log is the daemon's stdout/stderr, so this is where operators look.
	log.Printf("resume root=%s resumed=%v reason=%s detail=%q", s.root, resumed, reason, detail)
}

// recordStop notes why the stopping session did or did not publish a checkpoint.
func (s *Session) recordStop(reason string) {
	if s.workspaceDir == "" {
		return
	}
	s.mu.Lock()
	components := s.components
	s.mu.Unlock()
	writeJSON(s.workspaceDir, "meta.json", workspaceMeta{Components: components, LastStop: reason})
}
