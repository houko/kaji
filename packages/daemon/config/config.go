//go:build !js

package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"go.yaml.in/yaml/v3"
)

// PIDRecord is written to $KAJI_HOME/kaji.pid so CLI and desktop clients discover the live daemon.
type PIDRecord struct {
	StudioRevision int       `json:"studioRevision,omitempty"`
	PID            int       `json:"pid"`
	ListenAddr     string    `json:"listenAddr"`
	ServerID       string    `json:"serverId"`
	Version        string    `json:"version"`
	BuildSHA256    string    `json:"buildSHA256,omitempty"`
	DesktopManaged bool      `json:"desktopManaged,omitempty"`
	ServiceManaged bool      `json:"serviceManaged,omitempty"`
	StartedAt      time.Time `json:"startedAt"`
	// Executable is the binary the daemon process runs, so the desktop app can start it again when an update's daemon fails to come up.
	Executable string `json:"executable,omitempty"`
	// BalancerPID is the process that holds ListenAddr and passes connections on to this daemon; 0 when the daemon listens itself. The record is the balancer's then: it stays while one daemon takes over from another, and the balancer removes it.
	BalancerPID int `json:"balancerPid,omitempty"`
}

// KeypairFile persists the daemon's static X25519 identity.
type KeypairFile struct {
	PublicKey string `json:"publicKey"`
	SecretKey string `json:"secretKey"`
}

// Manager owns $KAJI_HOME configuration, identity keypair, and PID metadata.
type Manager struct {
	mu       sync.RWMutex
	homeDir  string
	cfgPath  string
	keyPath  string
	dbPath   string
	walPath  string
	config   protocol.DaemonConfig
	agentRef string
	serverID string
	keypair  relay.KeyPair

	// configSig tracks config.yaml's last known stat signature so UpdateConfig can skip
	// re-reading password_hash when no external process modified config.yaml.
	configSig fileSig
	// renamed tells that config.yaml still has names of an earlier version, which SaveMigrated replaces.
	renamed bool

	// lastAgentYAML caches the last sealed agent settings YAML and the storage stat signatures
	// so UpdateConfig for non-agent fields skips opening SQLite when nothing on disk changed.
	lastAgentYAML string
	lastAgentSigs agentStorageSigs

	// treeCache caches the stat-validated masked config tree for ReadConfigTree / GetConfigValue.
	treeCache atomic.Pointer[cachedConfigTree]
}

// ResolveHomeDir returns the active Kaji home directory.
func ResolveHomeDir(override string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	if env := strings.TrimSpace(os.Getenv("KAJI_HOME")); env != "" {
		return filepath.Abs(env)
	}
	if env := strings.TrimSpace(os.Getenv("PASEO_HOME")); env != "" {
		return filepath.Abs(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".kaji"), nil
}

// DefaultConfig returns the initial host settings.
func DefaultConfig() protocol.DaemonConfig {
	return protocol.DaemonConfig{
		ListenAddr:           "127.0.0.1:6767",
		RequireProtected:     true,
		DefaultProvider:      "claude",
		ServeWebUI:           true,
		InjectKajiTools:      true,
		TurnStallMinutes:     protocol.DefaultTurnStallMinutes,
		TurnRepeatCalls:      protocol.DefaultTurnRepeatCalls,
		TurnRetries:          protocol.DefaultTurnRetries,
		UsageLimitAutoResume: true,
		SendFailedChecks:     true,
		AutoCompact:          protocol.AutoCompactConfig{ThresholdPercent: protocol.DefaultAutoCompactThreshold},
		KeepAwake:            protocol.KeepAwakeSession,
		HostPressureWarnings: true,
		SwarmMaxTasks:        protocol.DefaultSwarmMaxTasks,
		SwarmMaxWorkers:      protocol.DefaultSwarmMaxWorkers,
		SwarmMaxCostUSD:      protocol.DefaultSwarmMaxCostUSD,
		SwarmMaxMinutes:      protocol.DefaultSwarmMaxMinutes,
		AutoUpdate:           protocol.AutoUpdateConfig{Enabled: true},
		GC:                   protocol.DefaultGCConfig(),
		AutoArchiveMerge:     true,
		Schedules: protocol.SchedulesConfig{
			MaxConcurrentRuns: protocol.DefaultScheduleMaxConcurrentRuns,
			StallMinutes:      protocol.DefaultScheduleStallMinutes,
		},
		TerminalProfiles: []protocol.TerminalProfile{
			{ID: "default", Name: "Default Shell", Default: true},
		},
	}
}

// Open initializes or loads $KAJI_HOME state.
func Open(homeDir string) (*Manager, error) {
	resolved, err := ResolveHomeDir(homeDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(resolved, 0o700); err != nil {
		return nil, fmt.Errorf("create home dir: %w", err)
	}
	m := &Manager{
		homeDir: resolved,
		cfgPath: filepath.Join(resolved, "config.yaml"),
		keyPath: filepath.Join(resolved, "secrets.key"),
		dbPath:  filepath.Join(resolved, "kaji.db"),
		walPath: filepath.Join(resolved, "kaji.db-wal"),
		config:  DefaultConfig(),
	}
	if err := m.loadOrInitConfig(); err != nil {
		return nil, err
	}
	if err := m.loadOrInitServerID(); err != nil {
		return nil, err
	}
	if err := m.loadOrInitKeypair(); err != nil {
		return nil, err
	}
	return m, nil
}

// OpenRecords gives access to the PID record and the log of a home without its settings, so a daemon can be found and stopped even when this version cannot read its config.
func OpenRecords(homeDir string) (*Manager, error) {
	resolved, err := ResolveHomeDir(homeDir)
	if err != nil {
		return nil, err
	}
	return &Manager{homeDir: resolved}, nil
}

func (m *Manager) HomeDir() string { return m.homeDir }

func (m *Manager) ServerID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.serverID
}

func (m *Manager) KeyPair() relay.KeyPair {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.keypair
}

func (m *Manager) Config() protocol.DaemonConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// UpdateConfig atomically persists a new daemon configuration.
func (m *Manager) UpdateConfig(fn func(*protocol.DaemonConfig)) (protocol.DaemonConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.config
	next.Providers = maps.Clone(m.config.Providers)
	next.PasswordHash = m.savedPasswordHashLocked()
	fn(&next)
	// The group layout marker is daemon-owned; a client replacing the whole config never carries it.
	next.KajiToolGroupsVersion, next.MergedCleanupVersion = m.config.KajiToolGroupsVersion, m.config.MergedCleanupVersion
	if next.ListenAddr == "" {
		next.ListenAddr = "127.0.0.1:6767"
	}
	if err := validateConfig(next); err != nil {
		return m.config, err
	}
	if err := m.saveConfigLocked(next); err != nil {
		return m.config, err
	}
	m.config = next
	return next, nil
}

// savedPasswordHashLocked is the password hash in config.yaml, which `kaji daemon set-password` writes from another process. A daemon that has not reloaded the file must not write its older one back.
func (m *Manager) savedPasswordHashLocked() string {
	path := m.configPath()
	if m.configSig.exists && statFile(path) == m.configSig {
		return m.config.PasswordHash
	}
	var saved struct {
		PasswordHash string `yaml:"password_hash"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || yaml.Unmarshal(raw, &saved) != nil {
		return m.config.PasswordHash
	}
	return saved.PasswordHash
}

// Reload rereads config.yaml from disk.
func (m *Manager) Reload() (protocol.DaemonConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadOrInitConfig(); err != nil {
		return m.config, err
	}
	return m.config, m.saveMigratedLocked()
}

// SetPassword stores a salted SHA-256 hash of password (empty clears password protection).
func (m *Manager) SetPassword(password string) error {
	_, err := m.UpdateConfig(func(c *protocol.DaemonConfig) {
		if password == "" {
			c.PasswordHash = ""
			return
		}
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		sum := sha256.Sum256(append(salt, []byte(password)...))
		c.PasswordHash = hex.EncodeToString(salt) + ":" + hex.EncodeToString(sum[:])
	})
	return err
}

// VerifyPassword checks password against the configured hash; returns true if no password is set.
func (m *Manager) VerifyPassword(password string) bool {
	m.mu.RLock()
	stored := m.config.PasswordHash
	m.mu.RUnlock()
	if envPass := os.Getenv("KAJI_PASSWORD"); envPass != "" {
		return subtle.ConstantTimeCompare([]byte(password), []byte(envPass)) == 1
	}
	if envPass := os.Getenv("PASEO_PASSWORD"); envPass != "" {
		return subtle.ConstantTimeCompare([]byte(password), []byte(envPass)) == 1
	}
	if stored == "" {
		return true
	}
	saltHex, wantHex, ok := strings.Cut(stored, ":")
	if !ok {
		return false
	}
	// Fast path for standard 16-byte salt + 32-byte SHA-256 digest: stack buffers, zero heap allocs.
	if len(saltHex) == 32 && len(wantHex) == 64 {
		var saltBuf [16]byte
		var wantBuf [32]byte
		if _, err := hex.Decode(saltBuf[:], []byte(saltHex)); err != nil {
			return false
		}
		if _, err := hex.Decode(wantBuf[:], []byte(wantHex)); err != nil {
			return false
		}
		h := sha256.New()
		h.Write(saltBuf[:])
		h.Write([]byte(password))
		var got [32]byte
		h.Sum(got[:0])
		return subtle.ConstantTimeCompare(got[:], wantBuf[:]) == 1
	}
	salt, err1 := hex.DecodeString(saltHex)
	want, err2 := hex.DecodeString(wantHex)
	if err1 != nil || err2 != nil {
		return false
	}
	got := sha256.Sum256(append(salt, []byte(password)...))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

// PairingOffer builds the current PairingOffer for QR / link pairing.
func (m *Manager) PairingOffer(listenAddr string) protocol.PairingOffer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	host, _ := os.Hostname()
	if listenAddr == "" {
		listenAddr = m.config.ListenAddr
	}
	directURL := "ws://" + listenAddr + "/ws"
	return protocol.PairingOffer{
		Version:          1,
		ServerID:         m.serverID,
		Hostname:         host,
		DirectURL:        directURL,
		DaemonPublicKey:  relay.EncodeKeyBase64(m.keypair.PublicKey),
		RequireProtected: m.config.RequireProtected,
	}
}

// WritePID atomically publishes the running daemon's PID and bound address.
func (m *Manager) WritePID(rec PIDRecord) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(m.homeDir, "kaji.pid"), b, 0o600)
}

// ReadPID reads the currently published PID record.
func (m *Manager) ReadPID() (PIDRecord, error) {
	b, err := os.ReadFile(filepath.Join(m.homeDir, "kaji.pid"))
	if err != nil {
		return PIDRecord{}, err
	}
	var rec PIDRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return PIDRecord{}, err
	}
	return rec, nil
}

// ClearPID removes the PID record file.
func (m *Manager) ClearPID() {
	_ = os.Remove(filepath.Join(m.homeDir, "kaji.pid"))
}

// ClearPIDIfOwned removes the PID record only when it still describes the daemon with this pid and start time, so a daemon that failed to start (or one being replaced) cannot withdraw the record of another daemon serving the same home.
func (m *Manager) ClearPIDIfOwned(pid int, startedAt time.Time) {
	rec, err := m.ReadPID()
	if err != nil || rec.PID != pid || !rec.StartedAt.Equal(startedAt) {
		return
	}
	m.ClearPID()
}

func (m *Manager) configPath() string {
	if m.cfgPath != "" {
		return m.cfgPath
	}
	return filepath.Join(m.homeDir, "config.yaml")
}

func (m *Manager) loadOrInitConfig() error {
	path := m.configPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		m.config.KajiToolGroupsVersion = protocol.KajiToolGroupsLayoutVersion
		protocol.MigrateMergedCleanup(&m.config)
		return m.saveConfigLocked(m.config)
	}
	if err != nil {
		return err
	}
	cfg := DefaultConfig()
	var ref string
	var renamed bool
	if len(raw) > 0 {
		var doc yaml.Node
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
			mapping := doc.Content[0]
			renamed = renameOldKeys(mapping)
			var hasAgentRef bool
			for i := 0; i+1 < len(mapping.Content); i += 2 {
				k := mapping.Content[i].Value
				if k == agentRefKey {
					hasAgentRef = true
					valNode := mapping.Content[i+1]
					if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!str" || uuid.Validate(valNode.Value) != nil {
						return errors.New("invalid agent settings reference")
					}
					ref = valNode.Value
					continue
				}
			}
			if hasAgentRef {
				for i := 0; i+1 < len(mapping.Content); i += 2 {
					k := mapping.Content[i].Value
					if isAgentKey(k) {
						return fmt.Errorf("edit %s through daemon config, not config.yaml", k)
					}
				}
			}
		}
		if err := doc.Decode(&cfg); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if ref != "" {
			data, sigs, err := m.loadSealedAgentYAML(ref)
			if err != nil {
				return err
			}
			if err := decodeAgentSettingsInto(&cfg, []byte(data)); err != nil {
				return err
			}
			m.lastAgentYAML = data
			m.lastAgentSigs = sigs
		}
	}
	if err := validateConfig(cfg); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	m.agentRef = ref
	m.configSig = statFile(path)
	m.renamed = renamed
	groups, merged := protocol.MigrateKajiToolGroups(&cfg), protocol.MigrateMergedCleanup(&cfg)
	if (groups || merged || ref == "" && (len(cfg.Providers) != 0 || len(cfg.CustomACP) != 0)) && !renamed {
		if err := m.saveConfigLocked(cfg); err != nil {
			return fmt.Errorf("migrate %s: %w", path, err)
		}
	}
	m.config = cfg
	m.invalidateTreeCache()
	return nil
}

// renamedKeys are the settings of versions that called sessions agents, with their names now.
var renamedKeys = [][2]string{
	{"agent_computer_use", "session_computer_use"},
	{"agent_max_cost_usd", "session_max_cost_usd"},
	{"child_agent_default_budget", "child_session_default_budget"},
	{"child_agent_model", "child_session_model"},
}

// renameOldKeys gives the settings of an earlier version their present names. A setting that also exists under its present name keeps that one.
func renameOldKeys(mapping *yaml.Node) bool {
	at := func(key string) int {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				return i
			}
		}
		return -1
	}
	changed := false
	for _, k := range renamedKeys {
		i := at(k[0])
		if i < 0 {
			continue
		}
		changed = true
		if at(k[1]) >= 0 {
			mapping.Content = slices.Delete(mapping.Content, i, i+2)
		} else {
			mapping.Content[i].Value = k[1]
		}
	}
	return changed
}

// renameOldTreeKeys is renameOldKeys for a decoded config.
func renameOldTreeKeys(tree map[string]any) bool {
	changed := false
	for _, k := range renamedKeys {
		value, ok := tree[k[0]]
		if !ok {
			continue
		}
		changed = true
		delete(tree, k[0])
		if _, ok := tree[k[1]]; !ok {
			tree[k[1]] = value
		}
	}
	return changed
}

// SaveMigrated writes config.yaml with the present names of its settings when it was read with those of an earlier version. The daemon calls it once it could open the database, because an earlier version that is started again on this home would ignore the present names, and with them the cost limits.
func (m *Manager) SaveMigrated() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveMigratedLocked()
}

func (m *Manager) saveMigratedLocked() error {
	if !m.renamed {
		return nil
	}
	if err := m.saveConfigLocked(m.config); err != nil {
		return fmt.Errorf("migrate %s: %w", m.configPath(), err)
	}
	m.renamed = false
	return nil
}

// validateConfig rejects setting values the daemon cannot run with.
func validateConfig(cfg protocol.DaemonConfig) error {
	if err := protocol.ValidateTurnStallMinutes(cfg.TurnStallMinutes); err != nil {
		return err
	}
	if err := protocol.ValidateTurnRepeatCalls(cfg.TurnRepeatCalls); err != nil {
		return err
	}
	if err := protocol.ValidateTurnRetries(cfg.TurnRetries); err != nil {
		return err
	}
	if err := protocol.ValidateBackupModels(cfg.BackupModels); err != nil {
		return err
	}
	if err := protocol.ValidateQuickReplies(cfg.QuickReplies); err != nil {
		return err
	}
	if err := protocol.ValidateLimitSettings(cfg); err != nil {
		return err
	}
	if err := cfg.Projects.Validate(); err != nil {
		return err
	}
	if err := cfg.Proxy.Validate(); err != nil {
		return err
	}
	if err := cfg.Worktrees.Validate(); err != nil {
		return err
	}
	if err := cfg.Schedules.Validate(); err != nil {
		return err
	}
	if err := cfg.WorkspaceCleanup.Validate(); err != nil {
		return err
	}
	if err := protocol.ValidateHostLabels(cfg.Placement.Labels); err != nil {
		return fmt.Errorf("placement.labels: %w", err)
	}
	if err := protocol.ValidateHostTaints(cfg.Placement.Taints); err != nil {
		return fmt.Errorf("placement.taints: %w", err)
	}
	if err := protocol.ValidateSwarmSettings(cfg); err != nil {
		return err
	}
	if err := cfg.AutoCompact.Validate(); err != nil {
		return err
	}
	if err := cfg.GC.Validate(); err != nil {
		return err
	}
	if err := cfg.EventWebhook.Validate(); err != nil {
		return err
	}
	if _, err := cfg.ArchiveFinishedDelay(); err != nil {
		return err
	}
	if err := cfg.ControlCenter.Validate(); err != nil {
		return err
	}
	if err := cfg.PullRequestEvents.Validate(); err != nil {
		return err
	}
	if err := cfg.CloudPool.Validate(); err != nil {
		return err
	}
	if err := cfg.Rollout.Validate(); err != nil {
		return err
	}
	if err := protocol.ValidateCloudConfig(cfg.Cloud); err != nil {
		return err
	}
	return protocol.ValidateKajiToolsModes(cfg)
}

func (m *Manager) saveConfigLocked(cfg protocol.DaemonConfig) error {
	return m.writeDaemonConfig(cfg)
}

// loadOrInitServerID makes a server ID only when there is none. The paired devices know the daemon by it and by its key pair, so either file is an error when it cannot be read and stays as it is: a new identity would lock all of them out, and the old one could not be brought back.
func (m *Manager) loadOrInitServerID() error {
	path := filepath.Join(m.homeDir, "server-id")
	b, err := os.ReadFile(path)
	if err == nil {
		m.serverID = strings.TrimSpace(string(b))
		if m.serverID == "" {
			return fmt.Errorf("read the server ID: %s is empty; put back a copy of it, or remove it to make a new one", path)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the server ID: %w", err)
	}
	m.serverID = "kaji-" + uuid.NewString()[:8]
	return WriteFileAtomic(path, []byte(m.serverID+"\n"), 0o600)
}

// loadOrInitKeypair makes a key pair only when there is none, like loadOrInitServerID.
func (m *Manager) loadOrInitKeypair() error {
	path := filepath.Join(m.homeDir, "daemon-keypair.json")
	b, err := os.ReadFile(path)
	if err == nil {
		if m.keypair, err = parseKeypair(b); err != nil {
			return fmt.Errorf("read the daemon's key: %s is damaged (%w); put back a copy of it, or remove it to make a new key and pair every device again", path, err)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the daemon's key: %w", err)
	}
	kp, err := relay.GenerateKeyPair()
	if err != nil {
		return err
	}
	m.keypair = kp
	out, err := json.MarshalIndent(KeypairFile{
		PublicKey: relay.EncodeKeyBase64(kp.PublicKey),
		SecretKey: relay.EncodeKeyBase64(kp.SecretKey),
	}, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, out, 0o600)
}

func parseKeypair(b []byte) (relay.KeyPair, error) {
	var kf KeypairFile
	if err := json.Unmarshal(b, &kf); err != nil {
		return relay.KeyPair{}, err
	}
	sec, err := relay.DecodeKeyBase64(kf.SecretKey)
	if err != nil {
		return relay.KeyPair{}, err
	}
	return relay.KeyPairFromSecret(sec[:])
}

// WriteFileAtomic writes data to a temporary sibling file and atomically renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
			return mkErr
		}
		tmp, err = os.CreateTemp(dir, ".tmp-*")
		if err != nil {
			return err
		}
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	// os.CreateTemp creates the file with mode 0600; skip redundant fchmod when perm matches.
	if perm != 0o600 {
		if err := tmp.Chmod(perm); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
