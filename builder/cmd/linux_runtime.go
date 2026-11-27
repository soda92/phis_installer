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
	appVersion := strings.TrimSpace(readFirstLine(filepath.Join(repoRoot, "VERSION")))
	runtimeVersion := config.GetLinuxRuntimeVersion()
	if runtimeVersion == "" {
		// Python 版本 + 依赖快照日期；依赖变化时手动更新
		runtimeVersion = "3.11.18.20261127"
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
			fmt.Sprintf("phis-runtime-linux-%s-x86_64.tar.zst", runtimeVersion))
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
	for _, dir := range []string{"packaging/arch/phis-runtime", "packaging/debian"} {
		dst := filepath.Join(repoRoot, dir, filepath.Base(linuxRuntimeOutput))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := copyFileTo(linuxRuntimeOutput, dst); err != nil {
			return err
		}
	}
	// 记录运行时版本，供 app 包声明依赖
	for _, path := range []string{
		filepath.Join(repoRoot, "packaging/arch/phis-runtime/VERSION"),
		filepath.Join(repoRoot, "packaging/debian/runtime-version"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(runtimeVersion+"\n"), 0o644); err != nil {
			return err
		}
	}

	// 8. 生成运行时安装器（.run，只装环境）
	runtimeRun := filepath.Join(repoRoot, "releases_linux",
		fmt.Sprintf("phis-runtime-%s-linux-x86_64.run", runtimeVersion))
	if err := buildRuntimeRunInstaller(workDir, runtimeDir, runtimeVersion, appVersion, runtimeRun); err != nil {
		return err
	}
	fmt.Printf("Runtime installer: %s\n", runtimeRun)
	return nil
}

// buildRuntimeRunInstaller 把 runtime/ 打成自解压 .run，只安装 Python 环境。
func buildRuntimeRunInstaller(workDir, runtimeDir, runtimeVersion, appVersion, out string) error {
	payload := filepath.Join(workDir, "run-payload")
	os.RemoveAll(payload)
	if err := os.MkdirAll(payload, 0o755); err != nil {
		return err
	}
	if err := copyDirTree(runtimeDir, payload); err != nil {
		return err
	}
	os.WriteFile(filepath.Join(payload, "VERSION"), []byte(runtimeVersion+"\n"), 0o644)
	os.WriteFile(filepath.Join(payload, "uninstall.sh"), []byte(runtimeUninstallScript), 0o755)

	payloadTar := filepath.Join(workDir, "runtime-payload.tar.zst")
	if err := runCmd(payload, "tar", "--zstd", "--owner=0", "--group=0", "-cf", payloadTar, "."); err != nil {
		return err
	}
	sum, err := fileSHA256(payloadTar)
	if err != nil {
		return err
	}
	header := strings.NewReplacer(
		"{{RUNTIME_VERSION}}", runtimeVersion,
		"{{APP_VERSION}}", appVersion,
		"{{SHA256}}", sum,
	).Replace(runtimeInstallerHeader)
	return writeRunFile(out, header, payloadTar)
}

func copyDirTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := copyFileTo(path, target); err != nil {
			return err
		}
		return os.Chmod(target, info.Mode())
	})
}

func writeRunFile(out, header, payloadTar string) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(header); err != nil {
		f.Close()
		return err
	}
	in, err := os.Open(payloadTar)
	if err != nil {
		f.Close()
		return err
	}
	if _, err := io.Copy(f, in); err != nil {
		in.Close()
		f.Close()
		return err
	}
	in.Close()
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(out, 0o755)
}

const runtimeUninstallScript = `#!/bin/sh
set -eu
PREFIX=$(cd "$(dirname "$0")" && pwd)
rm -rf "$PREFIX"
echo "运行时已卸载: $PREFIX"
`

const runtimeInstallerHeader = `#!/bin/sh
set -eu
RUNTIME_VERSION="{{RUNTIME_VERSION}}"
APP_VERSION="{{APP_VERSION}}"
PAYLOAD_SHA256="{{SHA256}}"
PREFIX=""
UNINSTALL=0

usage() {
  cat <<EOF
用法: $0 [--prefix DIR] [--uninstall]

安装 Python 运行时 $RUNTIME_VERSION（供公卫数字员工 $APP_VERSION 使用）。
默认安装到:
  root:   /opt/phis-runtime
  普通用户: ~/.local/lib/phis-runtime
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) PREFIX="$2"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage; exit 1 ;;
  esac
done

if [ -z "$PREFIX" ]; then
  if [ "$(id -u)" -eq 0 ]; then
    PREFIX="/opt/phis-runtime"
  else
    PREFIX="$HOME/.local/lib/phis-runtime"
  fi
fi

if [ "$UNINSTALL" -eq 1 ]; then
  [ -x "$PREFIX/uninstall.sh" ] || { echo "未安装: $PREFIX" >&2; exit 1; }
  exec "$PREFIX/uninstall.sh"
fi

for bin in tar zstd sha256sum awk; do
  command -v "$bin" >/dev/null 2>&1 || { echo "缺少依赖: $bin" >&2; exit 1; }
done

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
START=$(awk '/^__PAYLOAD_BELOW__$/{print NR+1; exit}' "$0")
tail -n +"$START" "$0" > "$TMP/payload.tar.zst"
echo "$PAYLOAD_SHA256  $TMP/payload.tar.zst" | sha256sum -c - >/dev/null

echo "安装 Python 运行时 $RUNTIME_VERSION 到 $PREFIX"
mkdir -p "$PREFIX"
tar --zstd -xf "$TMP/payload.tar.zst" -C "$PREFIX"
chmod 755 "$PREFIX/bin/python3" 2>/dev/null || true
mkdir -p "$PREFIX"
cat > "$PREFIX/uninstall.sh" <<EOF
#!/bin/sh
set -eu
rm -rf "$PREFIX"
echo "运行时已卸载: $PREFIX"
EOF
chmod 755 "$PREFIX/uninstall.sh"

echo "运行时版本: $("$PREFIX/bin/python3" -V 2>&1)"
echo "应用启动器会优先使用该运行时（或设置 PHIS_RUNTIME_DIR=$PREFIX）。"
exit 0
__PAYLOAD_BELOW__
`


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
