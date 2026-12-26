//go:build !js

package mcpdirectory

import (
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/distribution/reference"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/semver"
)

const (
	maxOptions   = 6
	maxInputs    = 60
	maxValueSize = 2000
)

var (
	entryName   = regexp.MustCompile(`^[A-Za-z0-9.-]{1,150}/[A-Za-z0-9._-]{1,100}$`)
	placeholder = regexp.MustCompile(`\{[A-Za-z0-9_.-]+\}`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,199}$`)
	headerName  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
	flagName    = regexp.MustCompile(`^--?[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	npmName     = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._~-]*/)?[a-z0-9][a-z0-9._~-]*$`)
	packageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// pinned is a version of PyPI or NuGet: the characters of ranges and tags such as "latest" are not in it.
	pinned = regexp.MustCompile(`^[0-9][0-9A-Za-z.+!_-]{0,99}$`)
	// credential finds inputs that hold one although the entry does not say so.
	credential = regexp.MustCompile(`(?i)token|secret|passw|api[_-]?key|authorization|credential`)
	// otherSource finds variables that make a runner take a package from elsewhere, or load more code than the package shown.
	otherSource = regexp.MustCompile(`(?i)^((npm_config|uv|pip|docker|nuget|ld|dyld)_.*|path|node_options|node_path|pythonpath|pythonstartup)$`)
)

// builder collects the inputs of one option. bad means that the entry holds text that must not get into a config.
type builder struct {
	inputs []protocol.McpDirectoryInput
	bad    bool
}

// text passes on text of the registry that gets into the config. "$" is refused altogether: "${NAME}" stands for a secret of the user there, and in a command line $NAME does as well.
func (b *builder) text(s string) string {
	if len(s) > maxValueSize || strings.ContainsFunc(s, func(r rune) bool { return r == '$' || !unicode.IsPrint(r) }) {
		b.bad = true
	}
	return s
}

// input adds an input and returns what stands for it in the config.
func (b *builder) input(name string, in input, required, secret bool) string {
	name = strings.Trim(strings.Map(func(r rune) rune {
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, name), "_-")
	if name == "" || len(name) > 200 {
		name = "value"
	}
	next := protocol.McpDirectoryInput{Name: name, Description: clean(in.Description, 500), Hint: clean(in.Placeholder, 200), Required: required, Secret: secret || in.IsSecret || credential.MatchString(name)}
	for _, c := range in.Choices[:min(len(in.Choices), 20)] {
		next.Choices = append(next.Choices, clean(c, 100))
	}
	switch {
	case next.Secret:
	case required:
		next.Default = b.text(in.Default)
	case next.Hint == "":
		next.Hint = clean(in.Default, 200)
	}
	for n := 2; ; n++ {
		i := slices.IndexFunc(b.inputs, func(have protocol.McpDirectoryInput) bool { return have.Name == next.Name })
		if i < 0 {
			break
		}
		if reflect.DeepEqual(b.inputs[i], next) {
			return "{" + next.Name + "}"
		}
		next.Name = name + "-" + string(rune('0'+n))
		if n == 9 {
			b.bad = true
			break
		}
	}
	b.inputs = append(b.inputs, next)
	b.bad = b.bad || len(b.inputs) > maxInputs
	return "{" + next.Name + "}"
}

// value is what in stands for in the config: its own text, with an input for each {name} in it, or an input for all of it.
func (b *builder) value(name string, in input) string {
	secret := in.IsSecret || credential.MatchString(name)
	if in.Value == "" || secret && !placeholder.MatchString(in.Value) {
		// A fixed text for a secret is an example of it.
		if in.Placeholder == "" {
			in.Placeholder = in.Value
		}
		return b.input(name, in, in.IsRequired, secret)
	}
	return placeholder.ReplaceAllStringFunc(b.text(in.Value), func(ref string) string {
		v := ref[1 : len(ref)-1]
		def := in.Variables[v]
		if def.Description == "" {
			def.Description = in.Description
		}
		if def.Value != "" {
			return b.text(def.Value)
		}
		return b.input(v, def, in.IsRequired || def.IsRequired, secret)
	})
}

func (b *builder) option(c protocol.McpServerConfig) (protocol.McpDirectoryOption, bool) {
	return protocol.McpDirectoryOption{Config: c, Inputs: b.inputs}, !b.bad
}

func remoteOption(r remote) (protocol.McpDirectoryOption, bool) {
	var b builder
	c := protocol.McpServerConfig{Type: "http"}
	if r.Type == "sse" {
		c.Type = "sse"
	}
	c.URL = b.value("url", input{Value: r.URL, IsRequired: true, Variables: r.Variables})
	// "1" may stand anywhere in an address, also for a port.
	u, err := url.Parse(placeholder.ReplaceAllString(c.URL, "1"))
	if err != nil || !strings.HasPrefix(c.URL, "https://") || u.Host == "" || u.User != nil || u.Fragment != "" || !plainASCII(c.URL) || strings.ContainsAny(u.Host+u.Path+u.RawQuery, "{}") {
		return protocol.McpDirectoryOption{}, false
	}
	c.Headers = b.named(r.Headers, headerName)
	return b.option(c)
}

// named are the variables or headers of an entry.
func (b *builder) named(list []namedInput, name *regexp.Regexp) map[string]string {
	if len(list) == 0 {
		return nil
	}
	out := make(map[string]string, len(list))
	for _, in := range list {
		if _, twice := out[in.Name]; twice || !name.MatchString(in.Name) {
			b.bad = true
			return nil
		}
		out[in.Name] = b.value(in.Name, in.input)
	}
	return out
}

func packageOption(p packageInfo) (protocol.McpDirectoryOption, bool) {
	var b builder
	none := protocol.McpDirectoryOption{}
	if p.Transport.Type != "stdio" && p.Transport.Type != "" {
		return none, false
	}
	c := protocol.McpServerConfig{Type: "stdio", Env: b.named(p.EnvironmentVariables, envName)}
	for name := range c.Env {
		if otherSource.MatchString(name) {
			return none, false
		}
	}
	from := func(official ...string) bool {
		return p.RegistryBaseURL == "" || slices.Contains(official, strings.TrimSuffix(p.RegistryBaseURL, "/"))
	}
	switch p.RegistryType {
	case "npm":
		if !npmName.MatchString(p.Identifier) || semver.Canonical("v"+p.Version)+semver.Build("v"+p.Version) != "v"+p.Version || !from("https://registry.npmjs.org") {
			return none, false
		}
		c.Command, c.Args = "npx", []string{"-y", p.Identifier + "@" + p.Version}
	case "pypi":
		if !packageName.MatchString(p.Identifier) || !pinned.MatchString(p.Version) || !from("https://pypi.org") {
			return none, false
		}
		c.Command, c.Args = "uvx", []string{p.Identifier + "@" + p.Version}
	case "nuget":
		if !packageName.MatchString(p.Identifier) || !pinned.MatchString(p.Version) || !from("https://api.nuget.org", "https://api.nuget.org/v3/index.json") {
			return none, false
		}
		c.Command, c.Args = "dnx", []string{p.Identifier + "@" + p.Version, "--yes"}
	case "oci":
		image, ok := imageOf(p)
		if !ok || !from("https://docker.io") {
			return none, false
		}
		args, ok := b.dockerArguments(p.RuntimeArguments)
		if !ok {
			return none, false
		}
		c.Command, c.Args = "docker", append([]string{"run", "-i", "--rm"}, args...)
		for _, v := range p.EnvironmentVariables {
			c.Args = append(c.Args, "-e", v.Name)
		}
		c.Args = append(c.Args, image)
	default:
		return none, false
	}
	if p.RegistryType != "oci" {
		// An argument for the runner can make it take another package than the one shown.
		for _, a := range p.RuntimeArguments {
			if v := a.Name + a.Value; v != "-y" && v != "--yes" {
				return none, false
			}
		}
	}
	args := b.arguments(p.PackageArguments)
	if len(args) > 0 && c.Command == "dnx" {
		args = append([]string{"--"}, args...)
	}
	c.Args = append(c.Args, args...)
	return b.option(c)
}

// imageOf is the full name of a container image with a tag that names a version, or a digest.
func imageOf(p packageInfo) (string, bool) {
	ref, err := reference.ParseNormalizedNamed(p.Identifier)
	if err != nil {
		return "", false
	}
	if reference.IsNameOnly(ref) {
		if ref, err = reference.WithTag(ref, p.Version); err != nil {
			return "", false
		}
	}
	_, fixed := ref.(reference.Digested)
	tagged, ok := ref.(reference.Tagged)
	if !fixed && (!ok || tagged.Tag() == "latest") {
		return "", false
	}
	return ref.String(), true
}

// dockerArguments are the arguments of "docker run" itself. Each is one word with its value in it, so that none takes the image shown for its own value and leaves another one to run.
func (b *builder) dockerArguments(list []argument) ([]string, bool) {
	var out []string
	long := map[string]string{"-e": "--env", "-v": "--volume", "-p": "--publish", "-u": "--user", "-w": "--workdir"}
	for _, a := range list {
		word := a.Name
		if a.Type == "positional" {
			word = a.Value
		}
		if slices.Contains([]string{"run", "-i", "--interactive", "--rm"}, word) {
			continue
		}
		if l, ok := long[a.Name]; ok {
			a.Name = l
		}
		if a.Type != "named" || !flagName.MatchString(a.Name) || !strings.HasPrefix(a.Name, "--") || a.Value == "" && a.Default == "" && !a.IsRequired {
			return nil, false
		}
		if v, wanted := b.argument(a.Name, a); wanted {
			out = append(out, a.Name+"="+v)
		}
	}
	return out, true
}

// arguments are those of the package's own program. An optional one without a value stays away: the program has a default of its own.
func (b *builder) arguments(list []argument) []string {
	var out []string
	for _, a := range list {
		switch a.Type {
		case "positional":
			name := a.ValueHint
			if name == "" {
				name = a.Name
			}
			if v, wanted := b.argument(name, a); wanted {
				out = append(out, v)
			}
		case "named":
			if !flagName.MatchString(a.Name) {
				b.bad = true
				return nil
			}
			if a.Value == "" && a.Default == "" && a.Placeholder == "" && a.Description == "" && a.Format == "" && len(a.Choices) == 0 {
				out = append(out, a.Name)
				continue
			}
			v, wanted := b.argument(a.Name, a)
			switch {
			case !wanted:
			case strings.HasPrefix(a.Name, "--"):
				out = append(out, a.Name+"="+v)
			default:
				out = append(out, a.Name, v)
			}
		default:
			b.bad = true
			return nil
		}
	}
	return out
}

// argument is the value of a, unless nothing asks for one.
func (b *builder) argument(name string, a argument) (string, bool) {
	// Refused even when it is left out: who writes it means harm, or an argument Kaji cannot pass on.
	b.text(a.Value)
	required := a.IsRequired
	fixed := a.Value != ""
	for _, ref := range placeholder.FindAllString(a.Value, -1) {
		fixed = false
		required = required || a.Variables[ref[1:len(ref)-1]].IsRequired
	}
	if !required && !fixed {
		return "", false
	}
	a.IsRequired = true
	return b.value(name, a.input), true
}
