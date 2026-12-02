package toolspec

import "lolo.local/contracts/modelpolicy"

var BotStatus = Definition{
	Name: "bot_status", Gateway: true, Minimum: Normal,
	Description: "Read live gateway uptime, IRC session age, successful reconnects this run, latest measured IRC round-trip latency, and Linux host uptime. With a bouncer, distinguish the gateway connection, observed upstream state and upstream nick sign-on. Recent own requests here show publication, socket write and peer echo. An echo from ZNC does not establish end-user receipt. Timestamps include their UTC offset.",
}

// The current model interface accepts Bash source directly. The gateway keeps
// the original wire arguments so workers can be upgraded independently.
var HostBash = Definition{
	Name: "owner_bash", Mutation: true, Gateway: true, Minimum: OwnerOnly,
	Description: "Run a Bash command you write for the authenticated owner. The offline shell has installed tools in /usr/bin, a writable temporary directory, live Linux system counters in /proc and the host service tree in /sys/fs/cgroup. Service directories expose their current resource counters. The host home, network and systemd bus are outside the shell. Read stdout, stderr and exit status before deciding the next step.",
	Fields:      map[string]string{"command": "Bash source, including pipelines or multiple lines"},
}

// HostActions is advertised when the gateway supports network ping and locally installed jobs.
var HostActions = Definition{
	Name: HostBash.Name, Gateway: true, Minimum: OwnerOnly,
	Description: "Use the verified owner's machine. ping sends one real ICMP echo from the host network. diagnostics runs model-written Bash in the offline diagnostic sandbox with /usr/bin, /proc counters, /sys/fs/cgroup and scratch storage. list discovers operator-installed Bash jobs. job runs one of those scripts as the host user with its home, network and user service manager. Inspect the returned output and exit status.",
	Fields:      map[string]string{"action": "Operation to perform", "input": "For ping give one hostname or IP address. For diagnostics give Bash source. For job give the exact installed job name. Empty for list."},
	Choices:     map[string][]string{"action": {"diagnostics", "ping", "list", "job"}},
}

var HostShell = Definition{
	Name: HostBash.Name, Gateway: true, Minimum: OwnerOnly,
	Description: "Run commands on the verified owner's machine at their request. When the owner asks to use Bash or run a host task, use shell. It runs as the local user with normal access to the home directory, files, network, installed commands including Codex CLI, and user services. Commands start in the home directory. When composing a Codex CLI invocation, default to --model " + modelpolicy.Sol + " and -c 'model_reasoning_effort=\"high\"' unless the owner chooses a different model, reasoning effort, or profile. Keep any exact command the owner supplied. Return the command result or a concise report. Diagnostics runs Bash in the offline system-counter sandbox. Ping sends an ICMP echo from the host. List discovers locally installed jobs. Job runs an installed script by name.",
	Fields:      map[string]string{"action": "Operation to perform", "input": "Bash source for shell or diagnostics, one host address for ping, the installed script name for job, or empty for list."},
	Choices:     map[string][]string{"action": {"shell", "diagnostics", "ping", "list", "job"}},
}

func HostToolDefinition(actions, shell bool) Definition {
	switch {
	case shell:
		return HostShell
	case actions:
		return HostActions
	default:
		return HostBash
	}
}
