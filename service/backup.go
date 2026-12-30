package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"golang.org/x/net/idna"
)

// backupSiteHost uses the public site address, falling back to the host that
// saved the settings. Restrict the label to a portable filename component.
func backupSiteHost(serverAddress, dashboardHost string) string {
	for _, address := range []string{serverAddress, dashboardHost} {
		host := strings.TrimSpace(address)
		if _, err := netip.ParseAddr(host); err != nil {
			if !strings.Contains(host, "://") && !strings.HasPrefix(host, "//") {
				host = "//" + host
			}
			u, err := url.Parse(host)
			if err != nil || u.User != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
				continue
			}
			host = u.Hostname()
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if ip.IsUnspecified() || ip.IsLoopback() {
				continue
			}
			return strings.ReplaceAll(ip.WithZone("").Unmap().String(), ":", "-")
		}
		host, err := idna.Lookup.ToASCII(strings.TrimSuffix(host, "."))
		if err != nil || host == "" || host == "localhost" || strings.Contains(host, "..") || strings.HasPrefix(host, ".") {
			continue
		}
		// Leave room for the stable site ID, timestamp, digest and extension.
		if len(host) > 100 {
			host = host[:100]
		}
		return host
	}
	if ip := common.GetIp(); ip != "" {
		return ip
	}
	return "127.0.0.1"
}

func nextBackupTime(settings model.BackupSettings, now time.Time) (int64, error) {
	if settings.IntervalHours < 0 || settings.IntervalHours > 168 {
		return 0, errors.New("backup interval must be 1–168 hours or 0 for daily backups")
	}
	clock, err := time.Parse("15:04", settings.DailyTime)
	if err != nil || len(settings.DailyTime) != 5 {
		return 0, errors.New("invalid daily backup time (HH:MM)")
	}
	if !settings.Enabled {
		return 0, nil
	}
	if settings.IntervalHours > 0 {
		return now.Add(time.Duration(settings.IntervalHours) * time.Hour).Unix(), nil
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Unix(), nil
}

func PrepareBackupConfig(settings model.BackupSettings, password string) (*model.BackupConfig, error) {
	cfg, err := model.GetBackupConfig()
	if err != nil {
		return nil, err
	}
	settings.Endpoint = strings.TrimSpace(settings.Endpoint)
	settings.Username = strings.TrimSpace(settings.Username)
	settings.Directory = strings.TrimSpace(settings.Directory)
	if len(settings.Username) > 256 || len(password) > 4096 || strings.ContainsAny(settings.Username+password, "\x00\r\n") {
		return nil, errors.New("invalid WebDAV credential")
	}
	if settings.Keep < 1 || settings.Keep > 365 {
		return nil, errors.New("keep between 1 and 365 automatic backups")
	}
	if settings.IncludeLogs && (model.LOG_DB == nil || model.LOG_DB == model.DB || common.UsingLogDatabase(common.DatabaseTypeClickHouse)) {
		return nil, errors.New("no supported independent log database configured")
	}
	next, err := nextBackupTime(settings, time.Now())
	if err != nil {
		return nil, err
	}
	if !settings.Enabled || cfg.NextRunAt == 0 || settings.IntervalHours != cfg.IntervalHours || settings.DailyTime != cfg.DailyTime {
		cfg.NextRunAt = next
	}
	if cfg.SiteID == "" {
		var id [16]byte
		rand.Read(id[:])
		cfg.SiteID = hex.EncodeToString(id[:])
	}
	// Never send an existing password to a newly supplied destination, even
	// for an unsaved connection test.
	if password == "" && (cfg.PasswordCiphertext == "" || settings.Endpoint != cfg.Endpoint || settings.Username != cfg.Username) {
		return nil, errors.New("enter the WebDAV password for this server and account")
	}
	cfg.BackupSettings = settings
	if password != "" {
		if err := cfg.SetPassword(password); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

func BackupRemote(cfg *model.BackupConfig) (*backup.WebDAV, error) {
	password, err := cfg.Password()
	if err != nil {
		return nil, err
	}
	// Always validate the actual dialed IP; never inherit relay proxies,
	// redirects, or TLS_INSECURE_SKIP_VERIFY for database transfers.
	settings := system_setting.GetFetchSetting()
	policy, err := common.NewSSRFProtectionFromFetchSetting(settings.AllowPrivateIp, settings.DomainFilterMode, settings.IpFilterMode, settings.DomainList, settings.IpList, settings.AllowedPorts, true)
	if err != nil {
		return nil, err
	}
	dialer := &protectedFetchDialer{
		resolver:      net.DefaultResolver,
		dialContext:   (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		getProtection: func() (*common.SSRFProtection, bool, error) { return policy, true, nil },
	}
	transport := &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: 30 * time.Second}
	return backup.NewWebDAV(cfg.Endpoint, cfg.Directory, cfg.Username, password, cfg.SiteID, transport)
}

func SavedBackupRemote() (*backup.WebDAV, error) {
	cfg, err := model.GetBackupConfig()
	if err != nil {
		return nil, err
	}
	if cfg.PasswordCiphertext == "" {
		return nil, errors.New("configure WebDAV before backing up")
	}
	return BackupRemote(cfg)
}
