package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"builder/internal/config"
	"github.com/spf13/cobra"
)

var linuxInstallerOutput string

var linuxInstallerCmd = &cobra.Command{
	Use:   "build-linux-installer",
	Short: "Build a self-contained Linux .run installer (launcher + bundled runtime)",
	Run: func(cmd *cobra.Command, args []string) {
		if err := buildLinuxInstaller(); err != nil {
			fmt.Println("Error:", err)
			os.Exit(1)
		}
	},
}

func init() {
	linuxInstallerCmd.Flags().StringVar(&linuxInstallerOutput, "output", "", "Output .run path")
	
	rootCmd.AddCommand(linuxInstallerCmd)
}

func buildLinuxInstaller() error {
	pyProject, err := filepath.Abs(config.GetPyProjectFile())
	if err != nil {
		return err
	}
	repoRoot := filepath.Dir(pyProject)
	version := strings.TrimSpace(readFirstLine(filepath.Join(repoRoot, "VERSION")))
	if version == "" {
		return fmt.Errorf("缺少 VERSION 文件")
	}

	embed := filepath.Join(repoRoot, "launcher", "pkg", "launcher", "embed", "app.pyz")
	if _, err := os.Stat(embed); err != nil {
		return fmt.Errorf("缺少 %s（先运行 uv run phis_build --build）", embed)
	}

	workDir, err := filepath.Abs(filepath.Join("build", "linux-installer"))
	if err != nil {
		return err
	}
	payload := filepath.Join(workDir, "payload")
	os.RemoveAll(workDir)
	if err := os.MkdirAll(payload, 0o755); err != nil {
		return err
	}

	// 1. Launcher（浏览器模式，不依赖 webkit）
	fmt.Println("Building Linux launcher")
	build := exec.Command("go", "build", "-tags", "embed", "-trimpath", "-o", filepath.Join(payload, "launcher"), ".")
	build.Dir = filepath.Join(repoRoot, "launcher")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build launcher: %w", err)
	}
	os.Chmod(filepath.Join(payload, "launcher"), 0o755)

	// 3. 静态文件
	mustCopy(filepath.Join(repoRoot, "config.toml"), filepath.Join(payload, "config.toml"), 0o644)
	mustCopy(filepath.Join(repoRoot, "packaging", "arch", "phis-automation-suite.desktop"), filepath.Join(payload, "phis-automation-suite.desktop"), 0o644)
	mustCopy(filepath.Join(repoRoot, "launcher", "winres", "icon.png"), filepath.Join(payload, "phis-automation-suite.png"), 0o644)
	if err := os.WriteFile(filepath.Join(payload, "phis-automation-suite"), []byte(wrapperScript), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(payload, "uninstall.sh"), []byte(uninstallScript), 0o755); err != nil {
		return err
	}

	// 4. payload
	payloadTar := filepath.Join(workDir, "payload.tar.zst")
	fmt.Println("Compressing payload")
	if err := runCmd(payload, "tar", "--zstd", "--owner=0", "--group=0", "-cf", payloadTar, "."); err != nil {
		return err
	}
	sum, err := fileSHA256(payloadTar)
	if err != nil {
		return err
	}

	// 5. header + payload
	if linuxInstallerOutput == "" {
		linuxInstallerOutput = filepath.Join(repoRoot, "releases_linux",
			fmt.Sprintf("phis-automation-suite-%s-linux-x86_64.run", version))
	}
	if err := os.MkdirAll(filepath.Dir(linuxInstallerOutput), 0o755); err != nil {
		return err
	}
	header := strings.NewReplacer(
		"{{VERSION}}", version,
		"{{SHA256}}", sum,
	).Replace(installerHeader)

	out, err := os.Create(linuxInstallerOutput)
	if err != nil {
		return err
	}
	if _, err := out.WriteString(header); err != nil {
		out.Close()
		return err
	}
	in, err := os.Open(payloadTar)
	if err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		in.Close()
		out.Close()
		return err
	}
	in.Close()
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(linuxInstallerOutput, 0o755); err != nil {
		return err
	}

	info, _ := os.Stat(linuxInstallerOutput)
	if info != nil {
		fmt.Printf("Linux installer: %s (%.1f MB, sha256=%s)\n", linuxInstallerOutput, float64(info.Size())/1024/1024, sum)
	}
	return nil
}

func mustCopy(src, dst string, mode os.FileMode) {
	if err := copyFileTo(src, dst); err != nil {
		fmt.Printf("Warning: copy %s: %v\n", src, err)
		return
	}
	os.Chmod(dst, mode)
}

const wrapperScript = `#!/bin/sh
set -eu
SELF=$(readlink -f "$0")
PREFIX=$(cd "$(dirname "$SELF")" && pwd)
DATA_DIR="${PHIS_DATA_DIR:-$HOME/.local/share/phis-automation-suite}"
mkdir -p "$DATA_DIR"
cd "$DATA_DIR"
if [ -f "$PREFIX/runtime.env" ]; then
  . "$PREFIX/runtime.env"
fi
if [ ! -f config.toml ]; then
  cp "$PREFIX/config.toml" ./config.toml
fi
exec "$PREFIX/launcher" "$@"
`

const uninstallScript = `#!/bin/sh
set -eu
PREFIX=$(cd "$(dirname "$0")" && pwd)
for f in "$HOME/.local/bin/phis-automation-suite" /usr/local/bin/phis-automation-suite; do
  if [ -L "$f" ] && [ "$(readlink -f "$f")" = "$PREFIX/phis-automation-suite" ]; then
    rm -f "$f"
  fi
done
rm -f "$HOME/.local/share/applications/phis-automation-suite.desktop"
rm -f /usr/local/share/applications/phis-automation-suite.desktop
rm -f "$HOME/.local/share/icons/hicolor/256x256/apps/phis-automation-suite.png"
rm -f /usr/local/share/icons/hicolor/256x256/apps/phis-automation-suite.png
rm -rf "$PREFIX"
echo "已卸载。数据目录保留：${PHIS_DATA_DIR:-$HOME/.local/share/phis-automation-suite}"
`

const installerHeader = `#!/bin/sh
set -eu
VERSION="{{VERSION}}"
PAYLOAD_SHA256="{{SHA256}}"
PREFIX=""
RUNTIME_DIR=""
UNINSTALL=0
NO_DESKTOP=0

usage() {
  cat <<EOF
用法: $0 [--prefix DIR] [--runtime-dir DIR] [--no-desktop] [--uninstall]

默认安装到:
  root:   /opt/phis-automation-suite
  普通用户: ~/.local/opt/phis-automation-suite
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --prefix) PREFIX="$2"; shift 2 ;;
    --runtime-dir) RUNTIME_DIR="$2"; shift 2 ;;
    --no-desktop) NO_DESKTOP=1; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage; exit 1 ;;
  esac
done

if [ -z "$PREFIX" ]; then
  if [ "$(id -u)" -eq 0 ]; then
    PREFIX="/opt/phis-automation-suite"
  else
    PREFIX="$HOME/.local/opt/phis-automation-suite"
  fi
fi

if [ "$UNINSTALL" -eq 1 ]; then
  [ -x "$PREFIX/uninstall.sh" ] || { echo "未安装: $PREFIX" >&2; exit 1; }
  exec "$PREFIX/uninstall.sh"
fi

for bin in tar zstd sha256sum awk; do
  command -v "$bin" >/dev/null 2>&1 || { echo "缺少依赖: $bin" >&2; exit 1; }
done

if [ -z "$RUNTIME_DIR" ] && [ -n "${PHIS_RUNTIME_DIR:-}" ]; then
  RUNTIME_DIR="$PHIS_RUNTIME_DIR"
fi
if [ -z "$RUNTIME_DIR" ]; then
  for d in /opt/phis-runtime "$HOME/.local/lib/phis-runtime" /usr/lib/phis-runtime; do
    if [ -x "$d/bin/python3" ]; then RUNTIME_DIR="$d"; break; fi
  done
fi
if [ -z "$RUNTIME_DIR" ]; then
  echo "未找到 Python 运行时。请先安装对应版本的 phis-runtime-<ver>-linux-x86_64.run，" >&2
  echo "或用 --runtime-dir 指定运行时目录。" >&2
  exit 1
fi

if [ "$(id -u)" -eq 0 ]; then
  BIN_DIR="/usr/local/bin"
  DESKTOP_DIR="/usr/local/share/applications"
  ICON_DIR="/usr/local/share/icons/hicolor/256x256/apps"
else
  BIN_DIR="$HOME/.local/bin"
  DESKTOP_DIR="$HOME/.local/share/applications"
  ICON_DIR="$HOME/.local/share/icons/hicolor/256x256/apps"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
START=$(awk '/^__PAYLOAD_BELOW__$/{print NR+1; exit}' "$0")
tail -n +"$START" "$0" > "$TMP/payload.tar.zst"
echo "$PAYLOAD_SHA256  $TMP/payload.tar.zst" | sha256sum -c - >/dev/null

echo "安装 公卫数字员工 $VERSION 到 $PREFIX"
mkdir -p "$PREFIX"
tar --zstd -xf "$TMP/payload.tar.zst" -C "$PREFIX"
chmod 755 "$PREFIX/launcher" "$PREFIX/phis-automation-suite" "$PREFIX/uninstall.sh"

if [ "$RUNTIME_DIR" != "/opt/phis-runtime" ] && [ "$RUNTIME_DIR" != "/usr/lib/phis-runtime" ] && [ "$RUNTIME_DIR" != "$HOME/.local/lib/phis-runtime" ]; then
  printf 'PHIS_RUNTIME_DIR=%s\nexport PHIS_RUNTIME_DIR\n' "$RUNTIME_DIR" > "$PREFIX/runtime.env"
else
  rm -f "$PREFIX/runtime.env"
fi

mkdir -p "$BIN_DIR"
ln -sf "$PREFIX/phis-automation-suite" "$BIN_DIR/phis-automation-suite"

if [ "$NO_DESKTOP" -eq 0 ]; then
  mkdir -p "$DESKTOP_DIR" "$ICON_DIR"
  install -m 644 "$PREFIX/phis-automation-suite.desktop" "$DESKTOP_DIR/phis-automation-suite.desktop"
  install -m 644 "$PREFIX/phis-automation-suite.png" "$ICON_DIR/phis-automation-suite.png"
  update-desktop-database -q "$DESKTOP_DIR" 2>/dev/null || true
  gtk-update-icon-cache -q "$(dirname "$(dirname "$ICON_DIR")")" 2>/dev/null || true
fi

cat <<EOF

安装完成。启动：
  $BIN_DIR/phis-automation-suite --desktop
  或从应用菜单打开「公卫数字员工」

数据目录：~/.local/share/phis-automation-suite（可用 PHIS_DATA_DIR 覆盖）
卸载：$0 --uninstall --prefix "$PREFIX"
EOF
exit 0
__PAYLOAD_BELOW__
`
