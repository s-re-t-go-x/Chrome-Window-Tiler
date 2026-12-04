package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"chrome-window-tiler-hub/internal/model"

	"github.com/egoist/mygo"
)

func sanitizeBackupFileName(alias, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(alias) {
		switch {
		case r < 0x20 || r == '\\' || r == '/' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Trim(b.String(), ". ")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func defaultSavePath(fileName string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if info, statErr := os.Stat(dl); statErr == nil && info.IsDir() {
			return filepath.Join(dl, fileName)
		}
	}
	return fileName
}

func (a *HubApp) buildAllProfilesZipBytes() (string, []byte, int, error) {
	settings := a.store.Snapshot()
	profiles := a.relay.ProfilesSnapshot()
	if len(profiles) == 0 {
		return "", nil, 0, errors.New("当前没有在线的 Profile 可导出")
	}
	a.sortProfilesByOrder(profiles)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	usedNames := make(map[string]bool, len(profiles))
	bundleProfiles := make([]model.HubBackupProfile, 0, len(profiles))

	for idx, p := range profiles {
		ws := model.NormalizeWorkspace(p.Workspace)
		base := sanitizeBackupFileName(p.Alias, fmt.Sprintf("profile-%d", idx+1))
		name := base
		suffix := 2
		for usedNames[strings.ToLower(name)] {
			name = fmt.Sprintf("%s_%d", base, suffix)
			suffix++
		}
		usedNames[strings.ToLower(name)] = true

		relPath := "profiles/" + name + ".json"
		rawWS, err := json.MarshalIndent(ws, "", "  ")
		if err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}
		fw, err := zw.Create(relPath)
		if err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}
		if _, err := fw.Write(rawWS); err != nil {
			_ = zw.Close()
			return "", nil, 0, err
		}

		metaCopy := p.HubMeta
		bundleProfiles = append(bundleProfiles, model.HubBackupProfile{
			UID:       p.UID,
			Alias:     p.Alias,
			File:      relPath,
			Workspace: ws,
			HubMeta:   metaCopy,
		})
	}

	bundle := model.HubBackupBundle{
		Format:     "tiler-hub-backup",
		Version:    1,
		ExportedAt: time.Now().Format(time.RFC3339),
		Global:     settings.Global,
		Profiles:   bundleProfiles,
	}
	rawBundle, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	bw, err := zw.Create("hub-backup.json")
	if err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	if _, err := bw.Write(rawBundle); err != nil {
		_ = zw.Close()
		return "", nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return "", nil, 0, err
	}

	fileName := fmt.Sprintf("tiler-hub-backup-%s.zip", time.Now().Format("20060102-150405"))
	return fileName, buf.Bytes(), len(bundleProfiles), nil
}

func (s HubService) ExportAllProfilesZipToFile() (model.SaveExportResult, error) {
	fileName, rawZip, count, err := s.app.buildAllProfilesZipBytes()
	if err != nil {
		return model.SaveExportResult{}, err
	}
	savedPath, err := s.app.showSaveDialog(mygo.SaveDialogOptions{
		Title:             "导出全部 Profile 配置 (ZIP)",
		DefaultPath:       defaultSavePath(fileName),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: "ZIP 备份包", Extensions: []string{"zip"}},
		},
	})
	if err != nil {
		if errors.Is(err, mygo.ErrCanceled) {
			return model.SaveExportResult{Canceled: true}, nil
		}
		return model.SaveExportResult{}, err
	}
	if strings.TrimSpace(savedPath) == "" {
		return model.SaveExportResult{Canceled: true}, nil
	}
	if !strings.EqualFold(filepath.Ext(savedPath), ".zip") {
		savedPath += ".zip"
	}
	if err := os.WriteFile(savedPath, rawZip, 0o600); err != nil {
		return model.SaveExportResult{}, fmt.Errorf("写入备份文件失败: %w", err)
	}
	return model.SaveExportResult{
		SavedPath:    savedPath,
		FileName:     filepath.Base(savedPath),
		ProfileCount: count,
	}, nil
}

func (s HubService) ExportProfileJSONToFile(uid string) (model.SaveExportResult, error) {
	prof, ok := s.app.relay.GetProfile(uid)
	if !ok {
		return model.SaveExportResult{}, errors.New("Profile 已离线")
	}
	ws := model.NormalizeWorkspace(prof.Workspace)
	rawJSON, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return model.SaveExportResult{}, err
	}
	fileName := sanitizeBackupFileName(prof.Alias, "profile") + "-config.json"
	savedPath, err := s.app.showSaveDialog(mygo.SaveDialogOptions{
		Title:             fmt.Sprintf("导出「%s」配置 (JSON)", prof.Alias),
		DefaultPath:       defaultSavePath(fileName),
		CreateDirectories: true,
		Filters: []mygo.FileFilter{
			{Name: "JSON 配置文件", Extensions: []string{"json"}},
		},
	})
	if err != nil {
		if errors.Is(err, mygo.ErrCanceled) {
			return model.SaveExportResult{Canceled: true}, nil
		}
		return model.SaveExportResult{}, err
	}
	if strings.TrimSpace(savedPath) == "" {
		return model.SaveExportResult{Canceled: true}, nil
	}
	if !strings.EqualFold(filepath.Ext(savedPath), ".json") {
		savedPath += ".json"
	}
	if err := os.WriteFile(savedPath, rawJSON, 0o600); err != nil {
		return model.SaveExportResult{}, fmt.Errorf("写入配置文件失败: %w", err)
	}
	return model.SaveExportResult{
		SavedPath:    savedPath,
		FileName:     filepath.Base(savedPath),
		ProfileCount: 1,
	}, nil
}

func validateBackupWorkspaceVersion(version int) error {
	if version == 0 {
		return errors.New("配置缺少有效的版本号，当前版本仅支持 v3 备份")
	}
	if version != 3 {
		return fmt.Errorf("不支持导入 v%d 配置，当前版本仅支持 v3 备份", version)
	}
	return nil
}

func (s HubService) ParseBackupZip(base64Data string) ([]model.BackupProfileEntry, error) {
	const (
		maxZipBytes        = 20 << 20
		maxEntryBytes      = 4 << 20
		maxTotalEntryBytes = 32 << 20
		maxZipEntries      = 256
	)

	trimmed := strings.TrimSpace(base64Data)
	if idx := strings.Index(trimmed, ","); idx >= 0 && strings.Contains(trimmed[:idx], "base64") {
		trimmed = trimmed[idx+1:]
	}
	if len(trimmed) > base64.StdEncoding.EncodedLen(maxZipBytes)+16 {
		return nil, errors.New("ZIP 文件过大（超过 20MB 限制）")
	}
	rawZip, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("解析 ZIP 数据失败: %w", err)
	}
	if len(rawZip) > maxZipBytes {
		return nil, errors.New("ZIP 文件过大（超过 20MB 限制）")
	}

	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return nil, fmt.Errorf("无法读取 ZIP 文件: %w", err)
	}
	if len(zr.File) > maxZipEntries {
		return nil, fmt.Errorf("ZIP 文件条目过多（超过 %d 个限制）", maxZipEntries)
	}

	errZipTotalSizeExceeded := errors.New("ZIP 解压总体积过大（超过 32MB 限制）")
	totalReadBytes := 0
	readEntry := func(zf *zip.File) ([]byte, error) {
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, maxEntryBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxEntryBytes {
			return nil, fmt.Errorf("文件 %s 体积过大", zf.Name)
		}
		totalReadBytes += len(data)
		if totalReadBytes > maxTotalEntryBytes {
			return nil, errZipTotalSizeExceeded
		}
		return data, nil
	}

	for _, zf := range zr.File {
		if path.Clean(zf.Name) == "hub-backup.json" {
			data, err := readEntry(zf)
			if err != nil {
				return nil, err
			}
			var bundle model.HubBackupBundle
			if err := json.Unmarshal(data, &bundle); err == nil && bundle.Format == "tiler-hub-backup" && len(bundle.Profiles) > 0 {
				out := make([]model.BackupProfileEntry, 0, len(bundle.Profiles))
				for i, bp := range bundle.Profiles {
					if len(bp.Workspace.Presets) == 0 {
						continue
					}
					if err := validateBackupWorkspaceVersion(bp.Workspace.Version); err != nil {
						return nil, fmt.Errorf("ZIP 备份配置 %d: %w", i+1, err)
					}
					alias := strings.TrimSpace(bp.Alias)
					if alias == "" {
						alias = fmt.Sprintf("配置 %d", i+1)
					}
					normWS := model.NormalizeWorkspace(bp.Workspace)
					normWS.Options.AllowExtendedUrlSchemes = false
					out = append(out, model.BackupProfileEntry{
						UID:       bp.UID,
						Alias:     alias,
						FileName:  bp.File,
						Workspace: normWS,
					})
				}
				if len(out) > 0 {
					return out, nil
				}
			}
		}
	}

	isSafeZipPath := func(name string) (string, bool) {
		if strings.Contains(name, "\\") {
			return "", false
		}
		cleaned := path.Clean(strings.TrimSpace(name))
		if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "/") || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return "", false
		}
		return cleaned, true
	}

	files := make([]*zip.File, 0, len(zr.File))
	for _, zf := range zr.File {
		cleaned, safe := isSafeZipPath(zf.Name)
		if !safe || cleaned == "hub-backup.json" {
			continue
		}
		if !zf.FileInfo().IsDir() && strings.HasSuffix(strings.ToLower(cleaned), ".json") {
			files = append(files, zf)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Name < files[j].Name
	})

	out := make([]model.BackupProfileEntry, 0, len(files))
	for _, zf := range files {
		cleaned, _ := isSafeZipPath(zf.Name)
		data, err := readEntry(zf)
		if err != nil {
			if errors.Is(err, errZipTotalSizeExceeded) {
				return nil, err
			}
			continue
		}
		var ws model.Workspace
		if err := json.Unmarshal(data, &ws); err != nil || len(ws.Presets) == 0 {
			continue
		}
		if err := validateBackupWorkspaceVersion(ws.Version); err != nil {
			return nil, fmt.Errorf("%s: %w", cleaned, err)
		}
		base := strings.TrimSuffix(path.Base(cleaned), path.Ext(cleaned))
		normWS := model.NormalizeWorkspace(ws)
		normWS.Options.AllowExtendedUrlSchemes = false
		out = append(out, model.BackupProfileEntry{
			Alias:     base,
			FileName:  cleaned,
			Workspace: normWS,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("ZIP 包中未找到有效的 Profile 配置文件")
	}
	return out, nil
}

func (s HubService) ImportProfileWorkspaceJSON(uid string, rawJSON string) (model.HubStateView, error) {
	const maxImportJSONBytes = 4 << 20
	if len(rawJSON) > maxImportJSONBytes {
		return model.HubStateView{}, errors.New("配置 JSON 体积过大（超过 4MB 限制）")
	}
	if _, ok := s.app.relay.GetProfile(uid); !ok {
		return model.HubStateView{}, errors.New("Profile 已离线")
	}
	var parsed model.Workspace
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return model.HubStateView{}, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if len(parsed.Presets) == 0 {
		return model.HubStateView{}, errors.New("配置 JSON 中缺少有效的方案列表（presets）")
	}
	if err := validateBackupWorkspaceVersion(parsed.Version); err != nil {
		return model.HubStateView{}, err
	}
	norm := model.NormalizeWorkspace(parsed)
	norm.Options.AllowExtendedUrlSchemes = false
	if err := s.app.pushProfileStateSync(uid, &norm, nil); err != nil {
		return model.HubStateView{}, fmt.Errorf("导入配置失败（扩展未确认）: %w", err)
	}
	s.app.relay.UpdateProfileLocal(uid, func(p *model.LiveProfile) {
		p.Workspace = norm
	})
	view := s.app.buildStateView()
	_ = stateEvent.Broadcast(view)
	return view, nil
}
