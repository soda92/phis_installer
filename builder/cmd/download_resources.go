package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"builder/internal/config"
	"github.com/spf13/cobra"
)

var downloadResourcesCmd = &cobra.Command{
	Use:   "download-resources",
	Short: "Download static resources (Python, VC Redist)",
	Run: func(cmd *cobra.Command, args []string) {
		resDir := config.GetResourcesDir()
		
		resources := config.GetStaticResources()
		if len(resources) == 0 {
			fmt.Println("No static resources configured. Using defaults.")
			resources = map[string]string{
				"python-3.11.9-embed-amd64.zip": "https://www.python.org/ftp/python/3.11.9/python-3.11.9-embed-amd64.zip",
				"VC_redist2015-2022.x64.exe":    "https://aka.ms/vs/17/release/vc_redist.x64.exe",
			}
		}

		for filename, url := range resources {
			destPath := filepath.Join(resDir, filename)
			// get-pip.py 需要跟随上游更新：旧脚本可能拒绝新版 pip wheel。
			if filename != "get-pip.py" {
				if _, err := os.Stat(destPath); err == nil {
					fmt.Printf("Resource %s already exists. Skipping.\n", filename)
					continue
				}
			}

			fmt.Printf("Downloading %s from %s...\n", filename, url)
			if err := downloadFile(destPath, url); err != nil {
				fmt.Printf("Error downloading %s: %v\n", filename, err)
				os.Exit(1)
			}
			fmt.Println("Download complete.")
		}
	},
}

func init() {
	rootCmd.AddCommand(downloadResourcesCmd)
}

func downloadFile(filepath string, url string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status: %s", resp.Status)
	}

	out, err := os.Create(filepath)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	return err
}
