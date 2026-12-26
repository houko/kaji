//go:build !js

package deploy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/login"
	"github.com/nsgo-dev/nsgo-deployer/platform/fly"
	"github.com/nsgo-dev/nsgo-deployer/project"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The names of the credentials are those of the library's own command, nsgo-deploy.
const (
	flyToken        = "FLY_API_TOKEN"
	railwayProject  = "RAILWAY_TOKEN" // for one project
	railwayAccount  = "RAILWAY_API_TOKEN"
	registryPass    = "REGISTRY_PASSWORD"
	registryServer  = "REGISTRY_SERVER"
	sshKeyFile      = "DEPLOY_SSH_KEY_FILE"
	sshPassphrase   = "DEPLOY_SSH_KEY_PASSPHRASE"
	sshPassword     = "DEPLOY_SSH_PASSWORD"
	sshPasswordHost = "DEPLOY_SSH_HOST"
)

// own are the credentials of the person who deploys, which no app may get.
var own = []string{flyToken, railwayProject, railwayAccount, registryPass, sshPassphrase, sshPassword}

// ServerNames are the secrets that name the server a password is for. They are no credentials, and hidden they would make two servers look the same to the person who confirms a plan.
var ServerNames = []string{sshPasswordHost, registryServer}

// railwayCheckAge is how long a Railway login that worked is not checked again, as a client asks for the status every few seconds while a deploy runs.
const railwayCheckAge = 10 * time.Minute

// source is a place that values come from.
type source func(name string) (string, bool)

// sources are asked in order. The workspace's .env and variables are not among them: a repository can bring those, and with DEPLOY_SSH_HOST there it could say itself that a person's password is for its server.
type sources []source

// find returns the first of names that a source has, and that source. What says which server a password is for has to come from the same source as the password.
func (all sources) find(names ...string) (name, value string, from source) {
	for _, from := range all {
		for _, name := range names {
			if value, ok := from(name); ok && value != "" {
				return name, value, from
			}
		}
	}
	return "", "", nil
}

// valueOf is the value of name in one source, or "".
func (from source) valueOf(name string) string {
	value, _ := from(name)
	return value
}

// refuseOwn fails if the file lists a credential that is set as a secret of the app. A project file may come from a stranger, and the app would get the credential of the person deploying.
func (all sources) refuseOwn(f *project.File) error {
	for _, secret := range f.App.SecretNames {
		for _, name := range own {
			if !strings.EqualFold(name, secret) {
				continue
			}
			for _, from := range all {
				if _, set := from(name); set {
					return fmt.Errorf("%s lists %s as a secret of the app, which would give your own credential to it: use another name", protocol.DeployFile, secret)
				}
			}
		}
	}
	return nil
}

// opened is a target that is ready to be asked, and what has to be known to answer a client.
type opened struct {
	target      deployer.Target
	app         deployer.App
	platform    string
	destination string
	warnings    []string // about the values of the app's secrets
	mask        *mask
}

// open reads the project file and signs in to the target a request names. Its error is ready for the client.
//
// adopt is the name of the app that may be taken over although something else created it, or "" for none.
func (s *Service) open(ctx context.Context, req protocol.DeployTargetRequest, adopt string) (*opened, error) {
	o := &opened{mask: s.newMask(req.WorkspaceID)}
	if err := s.openInto(ctx, o, req, adopt); err != nil {
		return nil, o.mask.error(answerInTime(ctx, err))
	}
	return o, nil
}

func (s *Service) openInto(ctx context.Context, o *opened, req protocol.DeployTargetRequest, adopt string) error {
	f, err := s.file(req.WorkspaceID)
	if err != nil {
		return err
	}
	t, ok := f.Targets[req.Target]
	if !ok {
		return fmt.Errorf("%s has no target %q; it has %s", protocol.DeployFile, req.Target, strings.Join(f.TargetNames(), ", "))
	}
	if name := appName(f, t); req.App != "" && req.App != name {
		if req.App == f.App.Name {
			return fmt.Errorf("%s calls the app %s on this target and not %s: open it again, and if that does not help, update this copy of Kaji, as older ones do not know that a target can name the app", protocol.DeployFile, name, req.App)
		}
		return fmt.Errorf("%s is about the app %s now and not about %s: open it again", protocol.DeployFile, name, req.App)
	}
	o.platform = t.Platform()
	stored, err := s.Secrets(req.WorkspaceID)
	if err != nil {
		// Without the value, the deploy would silently keep an older one on the platform.
		return fmt.Errorf("a secret of this workspace cannot be read: %w", err)
	}
	for name, value := range stored {
		if !slices.Contains(ServerNames, name) {
			o.mask.add(name, value)
		}
	}
	fromKaji := source(func(name string) (string, bool) { value, ok := stored[name]; return value, ok })
	all := sources{fromKaji, os.LookupEnv}
	if err := all.refuseOwn(f); err != nil {
		return err
	}
	for _, name := range own {
		if value, set := os.LookupEnv(name); set {
			o.mask.add(name, value)
		}
	}

	var creds project.Credentials
	if s.Target == nil {
		if creds, err = s.credentials(ctx, t, all, o.mask); err != nil {
			return err
		}
	}
	creds.Adopt = adopt
	// With Argo CD the manifests in Git have the secrets, which the library says in a warning of its own.
	deploysSecrets := t.ArgoCD == nil
	creds.Secret = func(name string) (string, bool) {
		if value, ok := fromKaji(name); ok {
			return value, true
		}
		value, ok := os.LookupEnv(name)
		switch {
		case ok:
			o.mask.add(name, value)
			if deploysSecrets {
				o.warnings = append(o.warnings, "the value of "+name+" comes from the environment of Kaji's daemon")
			}
		case deploysSecrets && !protocol.ValidSecretName(name):
			o.warnings = append(o.warnings, name+" keeps its value on the platform: Kaji stores secrets under upper-case names only")
		}
		return value, ok
	}
	if s.Target != nil {
		o.destination = t.Destination(nil)
		// The library makes the app only together with a target, and this one opens without an account.
		t.K8s, t.Railway, t.DockerHost, t.ArgoCD, t.Fly = nil, nil, nil, nil, &fly.Config{Org: "test", Region: "nrt"}
		f.Targets[req.Target], creds.FlyToken = t, deployer.NewSecret("test")
	}
	if o.target, o.app, err = f.Open(req.Target, creds); err != nil {
		return err
	}
	if s.Target != nil {
		o.target = s.Target(req.WorkspaceID, req.Target)
		if foreign, ok := o.target.(interface{ Adopt() deployer.Target }); ok && adopt != "" {
			o.target = foreign.Adopt()
		}
	} else {
		o.destination = t.Destination(o.target)
	}
	return nil
}

// appName is what the app of f is called on the target t.
func appName(f *project.File, t project.Target) string { return cmp.Or(t.Name, f.App.Name) }

// credentials collects what t needs. Kubernetes and Argo CD need nothing here: the library reads the user's standard kubeconfig, and changes the repository of Argo CD with the user's own git.
func (s *Service) credentials(ctx context.Context, t project.Target, all sources, m *mask) (project.Credentials, error) {
	var creds project.Credentials
	switch {
	case t.Fly != nil:
		if _, token, from := all.find(flyToken); from != nil {
			creds.FlyToken = deployer.NewSecret(token)
			break
		}
		token, ok, err := login.FlyTool()
		if err != nil {
			return creds, err
		}
		if !ok {
			return creds, errors.New("not signed in to Fly: run fly auth login on the computer of Kaji's daemon, or add the secret " + flyToken + " in Kaji")
		}
		hide(m, flyToken, token)
		creds.FlyToken = token
	case t.Railway != nil:
		if name, token, from := all.find(railwayProject, railwayAccount); from != nil {
			creds.RailwayToken, creds.RailwayProjectToken = deployer.NewSecret(token), name == railwayProject
		} else {
			tokens, err := s.railwayLogin(ctx, m)
			if err != nil {
				return creds, err
			}
			creds.RailwayTokenSource = tokens
		}
		if _, password, from := all.find(registryPass); from != nil {
			creds.RegistryPassword, creds.RegistryServer = deployer.NewSecret(password), from.valueOf(registryServer)
		}
	case t.DockerHost != nil:
		if _, _, from := all.find(sshKeyFile, sshPassword); from == nil {
			return creds, fmt.Errorf("no SSH login for %s: add the secret %s in Kaji, the path of a private key on the computer of Kaji's daemon, or %s together with %s", t.DockerHost.Host, sshKeyFile, sshPassword, sshPasswordHost)
		}
		if _, path, from := all.find(sshKeyFile); from != nil {
			key, err := os.ReadFile(path)
			if err != nil {
				return creds, fmt.Errorf("%s: %w", sshKeyFile, err)
			}
			m.add("DEPLOY_SSH_KEY", string(key))
			creds.SSHKey = deployer.NewSecret(string(key))
			if _, passphrase, from := all.find(sshPassphrase); from != nil {
				creds.SSHPassphrase = deployer.NewSecret(passphrase)
			}
		}
		var hosts []string // that the passwords are for
		if _, password, from := all.find(sshPassword); from != nil {
			creds.SSHPassword = deployer.NewSecret(password)
			hosts = append(hosts, from.valueOf(sshPasswordHost))
		}
		if _, password, from := all.find(registryPass); from != nil && t.DockerHost.Registry != nil {
			creds.RegistryPassword, creds.RegistryServer = deployer.NewSecret(password), from.valueOf(registryServer)
			// It passes through the server.
			hosts = append(hosts, from.valueOf(sshPasswordHost))
		}
		if len(hosts) > 0 {
			// The library takes one host for both passwords and refuses to send them to another one, so it gets the one that does not match.
			other := slices.IndexFunc(hosts, func(host string) bool { return !strings.EqualFold(host, t.DockerHost.Host) })
			creds.SSHHost = hosts[max(other, 0)]
			if creds.SSHHost == "" {
				return creds, fmt.Errorf("set %s beside the password to the server it is for: %s sends it to %s", sshPasswordHost, protocol.DeployFile, t.DockerHost.Host)
			}
		}
	}
	return creds, nil
}

// railwayLogin uses the login of the railway command line tool.
func (s *Service) railwayLogin(ctx context.Context, m *mask) (func(context.Context) (deployer.Secret, error), error) {
	tokens, ok, err := login.RailwayTool()
	if err != nil {
		return nil, err
	}
	const how = "run railway login on the computer of Kaji's daemon, or add the secret " + railwayProject + " or " + railwayAccount + " in Kaji"
	if !ok {
		return nil, errors.New("not signed in to Railway: " + how)
	}
	hidden := func(ctx context.Context) (deployer.Secret, error) {
		token, err := tokens(ctx)
		hide(m, railwayAccount, token)
		return token, err
	}
	// Railway says "Not Authorized" both to an old login and to one without access to the project, so the first is found out here.
	token, err := hidden(ctx)
	if err == nil {
		err = s.checkRailway(ctx, token)
	}
	if errors.Is(err, login.ErrExpired) {
		return nil, errors.New("the login of the railway command line tool has expired: " + how)
	}
	return hidden, err
}

func (s *Service) checkRailway(ctx context.Context, token deployer.Secret) error {
	value, _ := token.Reveal()
	s.mu.Lock()
	fresh := s.railwayToken == value && time.Since(s.railwayChecked) < railwayCheckAge
	s.mu.Unlock()
	if fresh {
		return nil
	}
	if _, err := login.RailwayUser(ctx, token); err != nil {
		return err
	}
	s.mu.Lock()
	s.railwayToken, s.railwayChecked = value, time.Now()
	s.mu.Unlock()
	return nil
}

func hide(m *mask, name string, secret deployer.Secret) {
	if value, ok := secret.Reveal(); ok {
		m.add(name, value)
	}
}
