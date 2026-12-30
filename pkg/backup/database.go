// Package backup builds compressed, offline-restorable database snapshots.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-sql-driver/mysql"
	"github.com/shirou/gopsutil/disk"
)

// Source uses the running connection for SQLite, including uncheckpointed WAL
// data. For server databases use a matching native dump tool, never a shell.
type Source struct {
	Type common.DatabaseType
	DB   *sql.DB
	DSN  string
}

func (s Source) snapshot(ctx context.Context, dir, path string) error {
	space, err := disk.Usage(dir)
	if err != nil {
		return err
	}
	const reserve = 64 << 20
	if space.Free < reserve {
		return errors.New("insufficient backup scratch space")
	}
	if s.Type == common.DatabaseTypeSQLite {
		if s.DB == nil {
			return errors.New("SQLite connection required")
		}
		var pages, pageSize uint64
		if err := s.DB.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
			return err
		}
		if err := s.DB.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
			return err
		}
		if pageSize == 0 || pages > (space.Free-reserve)/pageSize/2 {
			return errors.New("insufficient disk space for SQLite snapshot and archive")
		}
		_, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path)
		return err
	}

	cmd, err := s.dumpCommand(ctx)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cmd.Stdout = out
	// Do not log the command, DSN, environment or stderr: they may include secrets.
	runErr := cmd.Run()
	closeErr := out.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if runErr != nil {
		return fmt.Errorf("%s export failed: check client version, database privileges and available disk space", s.Type)
	}
	return closeErr
}

func (s Source) dumpCommand(ctx context.Context) (*exec.Cmd, error) {
	// Dump programs need their own environment, not the application's tokens,
	// session keys or SQL_DSN. Keep PATH for Debian's pg_wrapper.
	env := []string{"PATH=" + os.Getenv("PATH")}
	switch s.Type {
	case common.DatabaseTypePostgreSQL:
		u, err := url.Parse(s.DSN)
		if err != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Fragment != "" {
			return nil, errors.New("invalid PostgreSQL backup DSN")
		}
		// pg_dump parses the same libpq URL; keep credentials out of argv.
		password, _ := u.User.Password()
		if u.User != nil {
			u.User = url.User(u.User.Username())
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return nil, errors.New("invalid PostgreSQL connection parameters")
		}
		if q.Has("password") {
			password = q.Get("password")
			q.Del("password")
		}
		for key := range q {
			switch key {
			case "user", "host", "port", "dbname", "sslmode", "sslrootcert", "sslcert", "sslkey", "connect_timeout", "application_name", "target_session_attrs":
			default:
				return nil, errors.New("unsupported PostgreSQL backup connection parameter")
			}
		}
		u.RawQuery = q.Encode()
		cmd := exec.CommandContext(ctx, "pg_dump", "--no-password", "--format=custom", "--compress=0", "--dbname="+u.String())
		if cmd.Err != nil {
			return nil, errors.New("pg_dump is not installed")
		}
		cmd.Env = append(env, "PGPASSWORD="+password)
		return cmd, nil
	case common.DatabaseTypeMySQL:
		cfg, err := mysql.ParseDSN(s.DSN)
		if err != nil || cfg.DBName == "" || strings.HasPrefix(cfg.DBName, "-") {
			return nil, errors.New("invalid MySQL backup DSN")
		}
		path, err := exec.LookPath("mariadb-dump")
		maria := err == nil
		if !maria {
			path, err = exec.LookPath("mysqldump")
			if err != nil {
				return nil, errors.New("mysqldump or mariadb-dump is not installed")
			}
		}
		args := []string{"--no-defaults", "--single-transaction", "--quick", "--skip-lock-tables", "--hex-blob", "--no-tablespaces", "--default-character-set=utf8mb4", "--user=" + cfg.User}
		if !maria {
			args = append(args, "--set-gtid-purged=OFF")
		}
		switch cfg.Net {
		case "unix":
			args = append(args, "--protocol=SOCKET", "--socket="+cfg.Addr)
		case "tcp", "tcp4", "tcp6":
			host, port, err := net.SplitHostPort(cfg.Addr)
			if err != nil {
				return nil, errors.New("invalid MySQL backup address")
			}
			args = append(args, "--protocol=TCP", "--host="+host, "--port="+port)
		default:
			return nil, errors.New("unsupported MySQL backup transport")
		}
		if cfg.TLS != nil {
			if maria {
				args = append(args, "--ssl", "--ssl-verify-server-cert")
			} else {
				args = append(args, "--ssl-mode=VERIFY_IDENTITY")
			}
		}
		cmd := exec.CommandContext(ctx, path, append(args, cfg.DBName)...)
		cmd.Env = append(env, "MYSQL_PWD="+cfg.Passwd)
		return cmd, nil
	default:
		return nil, errors.New("unsupported backup database type")
	}
}
