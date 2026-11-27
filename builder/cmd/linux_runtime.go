package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"builder/internal/config"
	"github.com/spf13/cobra"
)

var (
	linuxRuntimeOutput string
	linuxRuntimeClean  bool
)

var linuxRuntimeCmd = &cobra.Command{
	Use:   "build-linux-runtime",
	Short: "Build a self-contained Linux Python runtime (python-build-standalone + deps)",
	Run: func(cmd *cobra.Command, args []string) {
		if err := buildLinuxRuntime(); err != nil {
			fmt.Println("Error:", err)
			os.Exit(1)
		}
	},
}

func init() {
	linuxRuntimeCmd.Flags().StringVar(&linuxRuntimeOutput, "output", "", "Output tarball path (default: releases_linux/phis-runtime-linux-<version>-x86_64.tar.zst)")
	linuxRuntimeCmd.Flags().BoolVar(&linuxRuntimeClean, "clean", true, "Clean build/linux-runtime before building")
	rootCmd.AddCommand(linuxRuntimeCmd)
}

func buildLinuxRuntime() error {
	pyProject, err := filepath.Abs(config.GetPyProjectFile())
	if err != nil {
		return err
	}
	repoRoot := filepath.Dir(pyProject)
	version := strings.TrimSpace(readFirstLine(filepath.Join(repoRoot, "VERSION")))
	if version == "" {
		version = config.GetVersion()
	}
	pythonVersion := config.GetLinuxRuntimePythonVersion()
	standaloneURL := config.GetLinuxRuntimeStandaloneURL()
	standaloneSHA := strings.ToLower(strings.TrimSpace(config.GetLinuxRuntimeStandaloneSHA256()))
	// 默认固定在 python-build-standalone 20261124 / CPython 3.11.18；
	// resources/config.toml 可按需覆盖（该文件不入库）。
	if pythonVersion == "" {
		pythonVersion = "3.11.18"
	}
	if standaloneURL == "" {
		standaloneURL = "https://github.com/astral-sh/python-build-standalone/releases/download/20261124/cpython-3.11.18%2B20261124-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz"
	}
	if standaloneSHA == "" {
		standaloneSHA = "d873f435e58d396a18858d4f52a335f1abe8cea385cb9d411ec511f958249d54"
	}

	workDir, err := filepath.Abs(filepath.Join("build", "linux-runtime"))
	if err != nil {
		return err
	}
	if linuxRuntimeClean {
		os.RemoveAll(workDir)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}

	// 1. 解析 Linux 3.11 依赖（本地 tracking_service 通过 wheel 单独安装）
	reqPath := filepath.Join(workDir, "requirements.txt")
	fmt.Println("Resolving Linux requirements for Python", pythonVersion)
	constraints := filepath.Join(config.GetResourcesDir(), "constraints-py311.txt")
	compile := exec.Command("uv", "pip", "compile", pyProject,
		"--python-version", "3.11",
		"--python-platform", "x86_64-unknown-linux-gnu",
		"--index-url", config.GetIndexURL(),
		"--no-emit-index-url",
		"-c", constraints,
		"-o", reqPath,
	)
	compile.Dir = repoRoot
	compile.Stdout = os.Stdout
	compile.Stderr = os.Stderr
	if err := compile.Run(); err != nil {
		return fmt.Errorf("uv pip compile: %w", err)
	}
	if err := dropLocalPathRequirement(reqPath, "tracking"); err != nil {
		return err
	}

	// 2. 本地 tracking_service wheel
	wheelDir := filepath.Join(workDir, "wheels")
	if err := os.MkdirAll(wheelDir, 0o755); err != nil {
		return err
	}
	fmt.Println("Building tracking_service wheel")
	build := exec.Command("uv", "build", "--wheel", "--out-dir", wheelDir, filepath.Join(repoRoot, "tracking_service"))
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build tracking_service: %w", err)
	}

	// 3. 下载并校验 python-build-standalone
	archive := filepath.Join(workDir, "python-standalone.tar.gz")
	fmt.Println("Downloading", standaloneURL)
	if err := downloadFile(archive, standaloneURL); err != nil {
		return err
	}
	if standaloneSHA != "" {
		sum, err := fileSHA256(archive)
		if err != nil {
			return err
		}
		if sum != standaloneSHA {
			return fmt.Errorf("python-build-standalone 校验失败: got %s want %s", sum, standaloneSHA)
		}
	}

	// 4. 解压为 runtime/
	runtimeDir := filepath.Join(workDir, "runtime")
	os.RemoveAll(runtimeDir)
	fmt.Println("Extracting Python runtime")
	if err := runCmd("", "tar", "-xzf", archive, "-C", workDir); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(workDir, "python"), runtimeDir); err != nil {
		return err
	}
	py := filepath.Join(runtimeDir, "bin", "python3")

	// 5. 安装依赖
	fmt.Println("Installing runtime dependencies")
	pipArgs := []string{"-m", "pip", "install", "--no-compile", "--no-cache-dir",
		"--no-warn-script-location", "-i", config.GetIndexURL(), "-r", reqPath}
	if err := runCmd(repoRoot, py, pipArgs...); err != nil {
		return fmt.Errorf("pip install requirements: %w", err)
	}
	wheels, _ := filepath.Glob(filepath.Join(wheelDir, "*.whl"))
	for _, wheel := range wheels {
		if err := runCmd(repoRoot, py, "-m", "pip", "install", "--no-compile", "--no-cache-dir",
			"--no-warn-script-location", wheel); err != nil {
			return fmt.Errorf("pip install %s: %w", wheel, err)
		}
	}

	// 6. 精简
	if err := slimLinuxRuntime(runtimeDir); err != nil {
		return err
	}

	// 7. 打包
	if linuxRuntimeOutput == "" {
		linuxRuntimeOutput = filepath.Join(repoRoot, "releases_linux",
			fmt.Sprintf("phis-runtime-linux-%s-x86_64.tar.zst", version))
	}
	if err := os.MkdirAll(filepath.Dir(linuxRuntimeOutput), 0o755); err != nil {
		return err
	}
	fmt.Println("Creating", linuxRuntimeOutput)
	if err := runCmd(workDir, "tar", "--zstd", "--owner=0", "--group=0", "-cf", linuxRuntimeOutput, "runtime"); err != nil {
		return err
	}
	info, _ := os.Stat(linuxRuntimeOutput)
	if info != nil {
		fmt.Printf("Linux runtime: %s (%.1f MB)\n", linuxRuntimeOutput, float64(info.Size())/1024/1024)
	}
	// 同步到打包目录，供 makepkg / dpkg 直接使用
	for _, dir := range []string{"packaging/arch", "packaging/debian"} {
		dst := filepath.Join(repoRoot, dir, filepath.Base(linuxRuntimeOutput))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := copyFileTo(linuxRuntimeOutput, dst); err != nil {
			return err
		}
	}
	return nil
}

func copyFileTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func readFirstLine(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
}

func runCmd(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func dropLocalPathRequirement(path, nameHint string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			kept = append(kept, line)
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), nameHint) && !strings.Contains(trimmed, "==") {
			continue
		}
		kept = append(kept, line)
	}
	return os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0o644)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func slimLinuxRuntime(root string) error {
	remove := []string{
		"lib/python3.11/test",
		"lib/python3.11/idlelib",
		"lib/python3.11/tkinter",
		"lib/python3.11/turtledemo",
		"lib/python3.11/ensurepip",
		"lib/python3.11/config-3.11-x86_64-linux-gnu",
		"lib/tcl9",
		"lib/tcl9.0",
		"lib/tk9.0",
		"lib/itcl4.3.8",
		"lib/thread3.0.6",
		"include",
		"share/man",
		"lib/pkgconfig",
	}
	for _, rel := range remove {
		if err := os.RemoveAll(filepath.Join(root, rel)); err != nil {
			return err
		}
	}
	for _, pattern := range []string{"bin/idle3*", "bin/2to3*", "bin/wish*", "bin/tclsh*"} {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			os.Remove(m)
		}
	}
	// 清 __pycache__ / .pyc（保留 dist-info 元数据）
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && info.Name() == "__pycache__" {
			return os.RemoveAll(path)
		}
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".pyc") {
			return os.Remove(path)
		}
		return nil
	})
}
