// Copyright 2026 ALTESSA SOLUTIONS INC.
// Use of this source code is governed by the MIT license that can be found in
// the LICENSE file.

package library

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/altessa-s/rmctl/internal/domain"
	"github.com/altessa-s/rmctl/internal/port"

	coreio "github.com/altessa-s/go-atlas-core/io"
)

// maxManifest bounds the backup manifest read: far above any library.
const maxManifest = 256 << 20

// ReadManifest reads the manifest of the backup directory dir; found is
// false when it holds none.
func ReadManifest(files port.LocalFiles, dir string) (domain.BackupManifest, bool, error) {
	path := filepath.Join(dir, domain.BackupManifestName)

	size, isDir, exists, err := files.Stat(path)
	switch {
	case err != nil:
		return domain.BackupManifest{}, false, err
	case !exists:
		return domain.BackupManifest{}, false, nil
	case isDir || size > maxManifest:
		return domain.BackupManifest{}, false, fmt.Errorf("%s: %w", path, domain.ErrBackupManifest)
	}

	r, err := files.Open(path)
	if err != nil {
		return domain.BackupManifest{}, false, err
	}

	defer func() { _ = r.Close() }()

	data, err := coreio.ReadAllLimited(r, maxManifest)
	if err != nil {
		if errors.Is(err, coreio.ErrReadLimitExceeded) {
			err = errors.Join(domain.ErrBackupManifest, err)
		}

		return domain.BackupManifest{}, false, fmt.Errorf("read %s: %w", path, err)
	}

	m, err := domain.ParseBackupManifest(data)
	if err != nil {
		return domain.BackupManifest{}, false, fmt.Errorf("%s: %w", path, err)
	}

	return m, true, nil
}
