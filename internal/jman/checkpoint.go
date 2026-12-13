package jman

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// A checkpoint is only published after successful sync and clean JDTLS exit.
// Its directory already identifies the project, tooling, build and artifacts.
// It is consumed before launching JDTLS so crashes cannot leave a trusted copy.
type workspaceCheckpoint struct {
	Version    int               `json:"version"`
	Root       string            `json:"root"`
	Files      map[string]string `json:"files"`
	ExtraRoots []string          `json:"extraRoots"`
}

func (s *Session) restoreCheckpoint() {
	path := filepath.Join(s.workspaceDir, "checkpoint.json")
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			s.setResume(false, reasonNoCheckpoint, "")
		} else {
			s.setResume(false, reasonCheckpointUnread, err.Error())
		}
		return
	}
	// Failure to consume the marker must never enable the resume fast path.
	if err := os.Remove(path); err != nil {
		s.setResume(false, reasonCheckpointUnread, "cannot consume checkpoint: "+err.Error())
		return
	}
	var saved workspaceCheckpoint
	switch {
	case json.Unmarshal(b, &saved) != nil:
		s.setResume(false, reasonCheckpointInvalid, "corrupt JSON")
		return
	case saved.Version != 1:
		s.setResume(false, reasonCheckpointInvalid, fmt.Sprintf("unsupported version %d", saved.Version))
		return
	case saved.Root != s.root:
		s.setResume(false, reasonCheckpointInvalid, "checkpoint belongs to another root")
		return
	case saved.Files == nil:
		s.setResume(false, reasonCheckpointInvalid, "checkpoint has no file list")
		return
	}
	if _, err := os.Stat(filepath.Join(s.workspaceDir, "data", ".metadata")); err != nil {
		s.setResume(false, reasonMetadataMissing, "")
		return
	}
	s.files = saved.Files
	s.extraRoots = saved.ExtraRoots
	s.setResume(true, reasonResumed, "")
	// Never restore syncValid: the new server must finish import and the
	// build/index readiness barrier before any query can use its results.
}

// saveCheckpoint returns "" on success, otherwise why nothing was published.
func (s *Session) saveCheckpoint() string {
	if s.workspaceDir == "" || s.lastSnapshot == "" {
		return "no-snapshot"
	}
	b, err := json.Marshal(workspaceCheckpoint{Version: 1, Root: s.root, Files: s.files, ExtraRoots: s.extraRoots})
	if err != nil {
		return "checkpoint-marshal-failed"
	}
	if err := writeFileAtomic(s.workspaceDir, "checkpoint.json", b); err != nil {
		return "checkpoint-write-failed"
	}
	return ""
}
