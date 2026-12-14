package pluginhost

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/netguard"
)

const (
	communityRepoTarballURL = "https://codeload.github.com/magpie-community/plugins/tar.gz/refs/heads/main"
	tarballMaxBytes         = 128 << 20 // 128 MiB limit on downloaded plugin archives
)

var (
	npmSpecRe    = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*(@[a-zA-Z0-9._+-]+)?$`)
	githubSpecRe = regexp.MustCompile(`^github:([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)(?:#([A-Za-z0-9._/-]+))?$`)
)

// InstalledPackageMeta describes an installed plugin directory's parsed metadata.
type InstalledPackageMeta struct {
	Package string
	Name    string
	Version string
	Icon    string
	Source  string
	Dir     string
}

type rawPackageJSON struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Dependencies map[string]string `json:"dependencies"`
	Magpie       struct {
		Name string `json:"name"`
		Icon string `json:"icon"`
	} `json:"magpie"`
}

// ValidatePackageSpec validates an npm package spec, github:owner/repo ref, or local path (tests only).
func ValidatePackageSpec(spec string, allowLocal bool) (sourceKind, cleanSpec, pkgName string, err error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") || strings.ContainsAny(trimmed, ";|&$`\n\r") {
		return "", "", "", fmt.Errorf("invalid plugin package specifier %q", spec)
	}
	if m := githubSpecRe.FindStringSubmatch(trimmed); len(m) > 0 {
		if strings.Contains(m[1], "..") || strings.Contains(m[2], "..") || strings.Contains(m[3], "..") {
			return "", "", "", fmt.Errorf("invalid github specifier %q", spec)
		}
		return "github", trimmed, trimmed, nil
	}
	if npmSpecRe.MatchString(trimmed) && !strings.Contains(trimmed, "..") {
		base := npmNameWithoutVersion(trimmed)
		return "npm", trimmed, base, nil
	}
	if allowLocal {
		abs, absErr := filepath.Abs(trimmed)
		if absErr == nil {
			if st, statErr := os.Stat(filepath.Join(abs, "package.json")); statErr == nil && !st.IsDir() {
				if pkg, readErr := parsePackageDir(abs); readErr == nil && pkg.Name != "" {
					return "local", abs, pkg.Name, nil
				}
			}
		}
	}
	return "", "", "", fmt.Errorf("unsupported plugin specifier %q (expected npm package name or github:owner/repo)", spec)
}

func npmNameWithoutVersion(spec string) string {
	if strings.HasPrefix(spec, "@") {
		slash := strings.IndexByte(spec, '/')
		if slash < 0 {
			return spec
		}
		rest := spec[slash+1:]
		if at := strings.IndexByte(rest, '@'); at >= 0 {
			return spec[:slash+1] + rest[:at]
		}
		return spec
	}
	if at := strings.IndexByte(spec, '@'); at >= 0 {
		return spec[:at]
	}
	return spec
}

func safeInstallSlug(pkg string) string {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, pkg)
	sum := sha256.Sum256([]byte(pkg))
	if len(cleaned) > 48 {
		cleaned = cleaned[:48]
	}
	return strings.Trim(cleaned, "._") + "-" + hex.EncodeToString(sum[:4])
}

func parsePackageDir(dir string) (rawPackageJSON, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return rawPackageJSON{}, fmt.Errorf("read package.json: %w", err)
	}
	var pkg rawPackageJSON
	if err := json.Unmarshal(b, &pkg); err != nil {
		return rawPackageJSON{}, fmt.Errorf("parse package.json: %w", err)
	}
	pkg.Name = strings.TrimSpace(pkg.Name)
	return pkg, nil
}

// InstallPackage installs an npm, github:owner/repo, or local plugin into baseDir.
func InstallPackage(ctx context.Context, httpClient *http.Client, baseDir, spec string, allowLocal bool) (InstalledPackageMeta, error) {
	sourceKind, cleanSpec, _, err := ValidatePackageSpec(spec, allowLocal)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	// The JS host runs with cwd = baseDir; persisting relative dirs would be resolved twice.
	baseDir = absIfNonEmpty(baseDir)

	if sourceKind == "local" {
		cleanSpec = absIfNonEmpty(cleanSpec)
		pkg, err := parsePackageDir(cleanSpec)
		if err != nil {
			return InstalledPackageMeta{}, err
		}
		name := strings.TrimSpace(pkg.Magpie.Name)
		if name == "" {
			name = pkg.Name
		}
		return InstalledPackageMeta{
			Package: pkg.Name,
			Name:    name,
			Version: pkg.Version,
			Icon:    strings.TrimSpace(pkg.Magpie.Icon),
			Source:  "local",
			Dir:     cleanSpec,
		}, nil
	}

	if err := os.MkdirAll(filepath.Join(baseDir, "plugins"), 0o755); err != nil {
		return InstalledPackageMeta{}, err
	}

	if sourceKind == "github" {
		return installFromGitHubSpec(ctx, httpClient, baseDir, cleanSpec)
	}

	// sourceKind == "npm"
	meta, npmErr := installFromNPM(ctx, baseDir, cleanSpec)
	if npmErr == nil {
		return meta, nil
	}
	// Community packages published inside magpie-community/plugins may be ahead of npm or npm blocked; fall back cleanly.
	basePkg := npmNameWithoutVersion(cleanSpec)
	if strings.HasPrefix(basePkg, "@magpie-community/") || strings.HasPrefix(basePkg, "magpie-") || strings.HasPrefix(basePkg, "opencode-") {
		if ghMeta, ghErr := installFromCommunityMonorepo(ctx, httpClient, baseDir, basePkg); ghErr == nil {
			return ghMeta, nil
		}
	}
	return InstalledPackageMeta{}, npmErr
}

func installFromNPM(ctx context.Context, baseDir, spec string) (InstalledPackageMeta, error) {
	pkgName := npmNameWithoutVersion(spec)
	stageRoot := filepath.Join(baseDir, "plugins", safeInstallSlug(pkgName))
	if err := os.RemoveAll(stageRoot); err != nil {
		return InstalledPackageMeta{}, err
	}
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return InstalledPackageMeta{}, err
	}

	pkgInit, _ := json.Marshal(map[string]any{"name": "switchyard-plugin-slot", "private": true})
	if err := os.WriteFile(filepath.Join(stageRoot, "package.json"), pkgInit, 0o644); err != nil {
		return InstalledPackageMeta{}, err
	}

	rt := ResolveRuntime()
	var cmd *exec.Cmd
	if rt.Runtime == "bun" && rt.Path != "" {
		cmd = exec.CommandContext(ctx, rt.Path, "add", "--cwd", stageRoot, "--no-save", spec)
	} else if npmPath, err := exec.LookPath("npm"); err == nil {
		cmd = exec.CommandContext(ctx, npmPath, "install", "--prefix", stageRoot, "--no-save", "--no-audit", "--no-fund", spec)
	} else {
		return InstalledPackageMeta{}, fmt.Errorf("neither bun nor npm binary found for npm package installation")
	}
	cmd.Env = append(os.Environ(), "CI=1")
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		return InstalledPackageMeta{}, fmt.Errorf("install %s: %v (%s)", spec, runErr, strings.TrimSpace(string(out)))
	}

	pkgDir := filepath.Join(stageRoot, filepath.FromSlash(pkgName))
	nmDir := filepath.Join(stageRoot, "node_modules", filepath.FromSlash(pkgName))
	if st, err := os.Stat(nmDir); err == nil && st.IsDir() {
		pkgDir = nmDir
	}
	pkg, err := parsePackageDir(pkgDir)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	display := strings.TrimSpace(pkg.Magpie.Name)
	if display == "" {
		display = pkg.Name
	}
	return InstalledPackageMeta{
		Package: pkg.Name,
		Name:    display,
		Version: pkg.Version,
		Icon:    strings.TrimSpace(pkg.Magpie.Icon),
		Source:  "npm",
		Dir:     pkgDir,
	}, nil
}

func installFromGitHubSpec(ctx context.Context, httpClient *http.Client, baseDir, spec string) (InstalledPackageMeta, error) {
	m := githubSpecRe.FindStringSubmatch(spec)
	if len(m) == 0 {
		return InstalledPackageMeta{}, fmt.Errorf("invalid github spec %q", spec)
	}
	owner, repo, ref := m[1], m[2], m[3]
	tarURL := fmt.Sprintf("https://codeload.github.com/%s/%s/tar.gz/HEAD", owner, repo)
	if ref != "" {
		tarURL = fmt.Sprintf("https://codeload.github.com/%s/%s/tar.gz/%s", owner, repo, ref)
	}
	if err := netguard.CheckURL(ctx, tarURL, false); err != nil {
		return InstalledPackageMeta{}, fmt.Errorf("blocked archive URL: %w", err)
	}
	raw, err := downloadBytes(ctx, httpClient, tarURL, tarballMaxBytes)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	targetDir := filepath.Join(baseDir, "plugins", safeInstallSlug(spec), "pkg")
	_ = os.RemoveAll(targetDir)
	if err := extractTarGz(raw, targetDir, ""); err != nil {
		return InstalledPackageMeta{}, err
	}
	pkg, err := parsePackageDir(targetDir)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	if err := installProdDepsIfNeeded(ctx, targetDir, pkg.Dependencies); err != nil {
		return InstalledPackageMeta{}, err
	}
	pkgKey := pkg.Name
	if pkgKey == "" {
		pkgKey = spec
	}
	display := strings.TrimSpace(pkg.Magpie.Name)
	if display == "" {
		display = pkgKey
	}
	return InstalledPackageMeta{
		Package: pkgKey,
		Name:    display,
		Version: pkg.Version,
		Icon:    strings.TrimSpace(pkg.Magpie.Icon),
		Source:  "github",
		Dir:     targetDir,
	}, nil
}

func installFromCommunityMonorepo(ctx context.Context, httpClient *http.Client, baseDir, targetPkgName string) (InstalledPackageMeta, error) {
	raw, err := downloadBytes(ctx, httpClient, communityRepoTarballURL, tarballMaxBytes)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	subDir, err := findCommunityPackageSubdir(raw, targetPkgName)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	targetDir := filepath.Join(baseDir, "plugins", safeInstallSlug(targetPkgName), "pkg")
	_ = os.RemoveAll(targetDir)
	if err := extractTarGz(raw, targetDir, subDir); err != nil {
		return InstalledPackageMeta{}, err
	}
	pkg, err := parsePackageDir(targetDir)
	if err != nil {
		return InstalledPackageMeta{}, err
	}
	if err := installProdDepsIfNeeded(ctx, targetDir, pkg.Dependencies); err != nil {
		return InstalledPackageMeta{}, err
	}
	display := strings.TrimSpace(pkg.Magpie.Name)
	if display == "" {
		display = pkg.Name
	}
	return InstalledPackageMeta{
		Package: pkg.Name,
		Name:    display,
		Version: pkg.Version,
		Icon:    strings.TrimSpace(pkg.Magpie.Icon),
		Source:  "github_community",
		Dir:     targetDir,
	}, nil
}

func installProdDepsIfNeeded(ctx context.Context, pkgDir string, deps map[string]string) error {
	if len(deps) == 0 {
		return nil
	}
	rt := ResolveRuntime()
	var cmd *exec.Cmd
	if rt.Runtime == "bun" && rt.Path != "" {
		cmd = exec.CommandContext(ctx, rt.Path, "install", "--cwd", pkgDir, "--production")
	} else if npmPath, err := exec.LookPath("npm"); err == nil {
		cmd = exec.CommandContext(ctx, npmPath, "install", "--prefix", pkgDir, "--omit=dev", "--no-audit", "--no-fund")
	} else {
		return nil
	}
	cmd.Env = append(os.Environ(), "CI=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("install dependencies in %s: %v (%s)", pkgDir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func downloadBytes(ctx context.Context, client *http.Client, url string, maxSize int64) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 45 * time.Second}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Switchyard-PluginInstaller/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download %s returned HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("archive exceeds max allowed size (%d bytes)", maxSize)
	}
	return data, nil
}

func findCommunityPackageSubdir(tarGz []byte, pkgName string) (string, error) {
	gr, err := gzip.NewReader(bytes.NewReader(tarGz))
	if err != nil {
		return "", err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.Split(filepath.ToSlash(hdr.Name), "/")
		// Expect `<root>/packages/<dir>/package.json`
		if len(parts) == 4 && parts[1] == "packages" && parts[3] == "package.json" {
			b, readErr := io.ReadAll(io.LimitReader(tr, 256<<10))
			if readErr != nil {
				continue
			}
			var parsed struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(b, &parsed) == nil && strings.TrimSpace(parsed.Name) == pkgName {
				return parts[1] + "/" + parts[2] + "/", nil
			}
		}
	}
	return "", fmt.Errorf("package %q not found in magpie-community/plugins", pkgName)
}

func extractTarGz(tarGz []byte, dstDir, onlySubdir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	absDst, err := filepath.Abs(dstDir)
	if err != nil {
		return err
	}
	gr, err := gzip.NewReader(bytes.NewReader(tarGz))
	if err != nil {
		return err
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		// Skip symlinks and non-regular files to prevent path escape.
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		slash := filepath.ToSlash(hdr.Name)
		idx := strings.IndexByte(slash, '/')
		if idx < 0 {
			continue
		}
		rel := strings.TrimPrefix(slash[idx+1:], "./")
		if rel == "" {
			continue
		}
		if onlySubdir != "" {
			if !strings.HasPrefix(rel, onlySubdir) {
				continue
			}
			rel = strings.TrimPrefix(rel, onlySubdir)
			if rel == "" {
				continue
			}
		}
		cleanRel := filepath.Clean(filepath.FromSlash(rel))
		if cleanRel == "." || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			continue
		}
		target := filepath.Join(absDst, cleanRel)
		if !strings.HasPrefix(target, absDst+string(os.PathSeparator)) && target != absDst {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o755|0o644)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(out, io.LimitReader(tr, tarballMaxBytes))
		clErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		if clErr != nil {
			return clErr
		}
	}
	return nil
}
