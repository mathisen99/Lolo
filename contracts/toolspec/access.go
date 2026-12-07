package toolspec

import (
	"slices"
	"strings"
)

// A stored rule is the minimum role required. Off disables even owner access.
type Level string

const (
	Normal    Level = "normal"
	Admin     Level = "admin"
	OwnerOnly Level = "owner"
	Off       Level = "off"
)

func (l Level) Valid() bool { return l == Normal || l == Admin || l == OwnerOnly || l == Off }
func (l Level) Allows(role string) bool {
	switch role {
	case "normal":
		return l == Normal
	case "admin":
		return l == Normal || l == Admin
	case "owner":
		return l == Normal || l == Admin || l == OwnerOnly
	default:
		return false
	}
}

type Operation struct {
	Name        string
	Minimum     Level
	Description string
}
type Policy map[string]Level
type Grants map[string][]string

func (g Grants) Has(name, op string) bool {
	ops, ok := g[name]
	return ok && (op == "" || slices.Contains(ops, op))
}
func Find(name string) (Definition, bool) {
	for _, d := range All {
		if name == d.Name {
			return d, true
		}
	}
	return Definition{}, false
}
func Default(key string) (Level, bool) {
	name, op, split := strings.Cut(key, ".")
	d, ok := Find(name)
	if !ok {
		return "", false
	}
	if !split {
		return d.Minimum, d.Minimum.Valid()
	}
	for _, a := range d.Operations {
		if a.Name == op {
			return a.Minimum, a.Minimum.Valid()
		}
	}
	return "", false
}
func (p Policy) Level(key string) Level {
	def, ok := Default(key)
	if !ok {
		return Off
	}
	if override, set := p[key]; set {
		floor := RoleFloor(key)
		if override != Off && !floor.Allows(string(override)) {
			return floor
		}
		return override
	}
	if key == Botbin.Name+".companion" {
		return p.Level(Botbin.Name + ".overflow")
	}
	return def
}

// Minimum role that an owner-configured operation rule may never lower.
func RoleFloor(rule string) Level {
	switch rule {
	case FeedWatches.Name, RevisePage.Name, PageStatus.Name + ".pending", PublishPage.Name, PageReview.Name, ReplyProtection.Name, ChannelChange.Name, RoleChange.Name:
		return Admin
	case ModelSettings.Name, HostBash.Name, HostImage.Name, CreateGame.Name, GameTask.Name:
		return OwnerOnly
	case Python.Name + ".network", Spending.Name + ".others":
		return OwnerOnly
	case Preferences.Name + ".others", Reports.Name + ".list", Reports.Name + ".close", ChannelRules.Name + ".set", ChannelRules.Name + ".remove":
		return Admin
	}
	return Normal
}

// ChannelAdmin is an effective role derived for a single room, never a network assignment.
const ChannelAdmin = "channel_admin"

func roleForTool(role, name string) string {
	if role != ChannelAdmin {
		return role
	}
	switch name {
	case ChannelRules.Name, PageReview.Name, PageStatus.Name, PublishPage.Name, RevisePage.Name, FeedWatches.Name, Notes.Name:
		return "admin"
	}
	return "normal"
}

func (p Policy) Allows(role, name, op string) bool {
	role = roleForTool(role, name)
	d, ok := Find(name)
	if !ok || !RoleFloor(name).Allows(role) || !p.Level(name).Allows(role) {
		return false
	}
	if op == "" {
		return len(d.Operations) == 0
	}
	if !RoleFloor(name + "." + op).Allows(role) {
		return false
	}
	return p.Level(name + "." + op).Allows(role)
}
func (p Policy) Grants(actorRole string) Grants {
	out := Grants{}
	for _, d := range All {
		role := roleForTool(actorRole, d.Name)
		if !RoleFloor(d.Name).Allows(role) || !p.Level(d.Name).Allows(role) {
			continue
		}
		if len(d.Operations) == 0 {
			out[d.Name] = []string{}
			continue
		}
		for _, op := range d.Operations {
			if p.Allows(role, d.Name, op.Name) {
				out[d.Name] = append(out[d.Name], op.Name)
			}
		}
	}
	return out
}
