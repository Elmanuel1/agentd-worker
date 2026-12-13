package sandbox

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	betaSkills = "skills-2025-10-02"
	// maxSkillBundle is the most a skill bundle may be: agentd's Skills upload limit.
	maxSkillBundle = 64 << 20
)

// SkillRef is one skill an agent attaches.
type SkillRef struct {
	ID      string `json:"skill_id"`
	Version string `json:"version"`
}

type agentSkills struct {
	Skills     []SkillRef `json:"skills"`
	Multiagent *struct {
		Agents []agentSkills `json:"agents"`
	} `json:"multiagent"`
}

// RosterSkills lists the skills of the session's sub-agents that its own agent does not attach,
// each once. ant downloads only the session agent's skills; live mounts every agent's (IM-6).
func (a API) RosterSkills(ctx context.Context) ([]SkillRef, error) {
	resp, err := a.do(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(string(a.Item.Session)), betaSessions, "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var session struct {
		Agent agentSkills `json:"agent"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return nil, fmt.Errorf("reading the session: %w", err)
	}
	seen := map[string]bool{}
	for _, s := range session.Agent.Skills {
		seen[s.ID] = true
	}
	var out []SkillRef
	var walk func(agentSkills)
	walk = func(agent agentSkills) {
		if agent.Multiagent == nil {
			return
		}
		for _, member := range agent.Multiagent.Agents {
			for _, s := range member.Skills {
				if !seen[s.ID] {
					seen[s.ID] = true
					out = append(out, s)
				}
			}
			walk(member)
		}
	}
	walk(session.Agent)
	return out, nil
}

// StageSkills unpacks each of the sub-agents' skills into dir, where ant puts the session agent's:
// dir/<the bundle's directory>/. Any failure fails the whole: a sub-agent does not run without its
// skills.
func (a API) StageSkills(ctx context.Context, dir string) error {
	refs, err := a.RosterSkills(ctx)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		version, err := a.skillVersion(ctx, ref)
		if err != nil {
			return err
		}
		path := "/v1/skills/" + url.PathEscape(ref.ID) + "/versions/" + url.PathEscape(version) + "/content"
		resp, err := a.do(ctx, http.MethodGet, path, betaSkills, "", nil)
		if err != nil {
			return err
		}
		bundle, err := io.ReadAll(io.LimitReader(resp.Body, maxSkillBundle+1))
		_ = resp.Body.Close()
		if err != nil {
			return err
		}
		if len(bundle) > maxSkillBundle {
			return fmt.Errorf("skill %s: the bundle is over %d bytes", ref.ID, maxSkillBundle)
		}
		if err := unpackSkill(bundle, dir); err != nil {
			return fmt.Errorf("skill %s: %w", ref.ID, err)
		}
	}
	return nil
}

// skillVersion is ref's version, with "latest" (or none) read from the skill.
func (a API) skillVersion(ctx context.Context, ref SkillRef) (string, error) {
	if ref.Version != "" && ref.Version != "latest" {
		return ref.Version, nil
	}
	resp, err := a.do(ctx, http.MethodGet, "/v1/skills/"+url.PathEscape(ref.ID), betaSkills, "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var skill struct {
		LatestVersion string `json:"latest_version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&skill); err != nil || skill.LatestVersion == "" {
		return "", fmt.Errorf("skill %s: the answer names no latest version", ref.ID)
	}
	return skill.LatestVersion, nil
}

// unpackSkill writes a bundle's files under dir, keeping their permission bits as ant does.
func unpackSkill(bundle []byte, dir string) error {
	zr, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		return err
	}
	root := filepath.Clean(dir) + string(filepath.Separator)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(target, root) || !strings.Contains(f.Name, "/") {
			return fmt.Errorf("%s is not inside the bundle's directory", f.Name)
		}
		if err := writeSkillFile(f, target); err != nil {
			return err
		}
	}
	return nil
}

func writeSkillFile(f *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := f.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode|0o400)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, io.LimitReader(src, maxSkillBundle)); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}
