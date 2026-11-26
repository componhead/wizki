package fx

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"wizki/core"
	"wizki/i18n"
)

// maxExportFile è il limite di lettura per un singolo file dell'export: un
// conversations.json di centinaia di chat pesa decine di MB, non GB.
const maxExportFile = 1 << 30

// LoadClaudeExport legge i file utili (core.WantedClaudeFile) di un export di
// Claude: uno zip, una cartella che contiene gli zip (anche in sottocartelle),
// una cartella con gli zip già estratti, o un singolo conversations.json. Il
// nome di ogni file è il suo path relativo, con dentro il nome dello zip da
// cui viene: due parti dell'export con lo stesso file restano distinte. Gli
// zip non vengono estratti su disco.
func LoadClaudeExport(p string) ([]core.ExportFile, error) {
	d := i18n.T()
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	var files []core.ExportFile
	if !info.IsDir() {
		if strings.EqualFold(filepath.Ext(p), ".zip") {
			files, err = readExportZip(p, filepath.Base(p))
		} else {
			var b []byte
			if b, err = readLimited(p); err == nil {
				if core.IsClaudeManifest(b) {
					return nil, fmt.Errorf(d.ClaudeManifest, p)
				}
				files = []core.ExportFile{{Name: filepath.Base(p), Data: b}}
			}
		}
	} else {
		err = filepath.WalkDir(p, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, err := filepath.Rel(p, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.EqualFold(filepath.Ext(path), ".zip") {
				zf, err := readExportZip(path, rel)
				files = append(files, zf...)
				return err
			}
			if !core.WantedClaudeFile(rel) {
				return nil
			}
			b, err := readLimited(path)
			files = append(files, core.ExportFile{Name: rel, Data: b})
			return err
		})
	}
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf(d.ClaudeNoExport, p)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

// readExportZip legge da uno zip i file che servono, con il nome dello zip
// (prefix) davanti al loro path.
func readExportZip(path, prefix string) ([]core.ExportFile, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer r.Close()
	var out []core.ExportFile
	for _, f := range r.File {
		if f.FileInfo().IsDir() || !core.WantedClaudeFile(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", path, f.Name, err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxExportFile))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", path, f.Name, err)
		}
		out = append(out, core.ExportFile{Name: prefix + "/" + strings.TrimPrefix(f.Name, "/"), Data: b})
	}
	return out, nil
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxExportFile))
}
