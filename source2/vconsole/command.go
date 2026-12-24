package vconsole

import (
	"math"
	"net/netip"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// maxCommand is the shortest command the engine refuses to run for its
// length, in bytes. It logs a warning in place of running it.
const maxCommand = 511

// split cuts console text into commands at each semicolon or line break
// outside quotes, as the console does.
func split(commands string) []string {
	var found []string
	start, quoted := 0, false
	for i := range len(commands) {
		switch c := commands[i]; {
		case c == '"':
			quoted = !quoted
		case (c == ';' || c == '\n') && !quoted:
			found = append(found, commands[start:i])
			start = i + 1
		}
	}
	return append(found, commands[start:])
}

// splitName cuts a command into its first word, without quotes, and the rest.
func splitName(command string) (string, string) {
	command = strings.TrimSpace(command)
	name, rest := command, ""
	if end := strings.IndexAny(command, " \t"); end >= 0 {
		name, rest = command[:end], strings.TrimSpace(command[end+1:])
	}
	return strings.Trim(name, `"`), rest
}

// checkCommands refuses console text the engine would drop without a word.
func checkCommands(commands string) error {
	// Refuse text the engine cannot read or drops whole.
	if strings.ContainsRune(commands, 0) {
		return errors.New("a console command cannot hold a NUL")
	}
	lower := strings.ToLower(commands)
	if strings.Contains(lower, "jump") && strings.Contains(lower, "attack") {
		return errors.New("the game drops console input that holds both jump and attack; send them apart")
	}

	// Refuse a command too long for its buffer.
	for _, command := range split(commands) {
		if len(command) >= maxCommand {
			return errors.Errorf("a console command is %d bytes; the game runs at most %d", len(command), maxCommand-1)
		}
	}
	return nil
}

// Guard refuses commands that would strand a session: ones that end the game
// before its variables are restored, and ones that connect to a server
// outside this computer and its private networks. The game runs insecure, so
// it could not join a secured server anyway. Guard catches slips; it is not a
// security boundary, since an alias or a config can still hide a command.
func Guard(commands string) error {
	for _, command := range split(commands) {
		name, rest := splitName(command)
		switch name = strings.ToLower(strings.TrimLeft(name, "+")); name {
		case "quit", "exit", "_restart":
			return errors.Errorf("%s ends the game before its settings are restored; quit through the session instead", name)
		case "connect", "redirect":
			address, _ := splitName(rest)
			if address != "" && !localAddress(address) {
				return errors.Errorf("%s reaches only servers on this computer or a private network, not %s", name, address)
			}
		}
	}
	return nil
}

// sharedNetwork is the address block carriers and private overlay networks
// share, which is not routed on the internet.
var sharedNetwork = netip.MustParsePrefix("100.64.0.0/10")

// localAddress reports whether address, with an optional port, names this
// computer or a private network.
func localAddress(address string) bool {
	// Read the host, in brackets when it is IPv6 with a port.
	host := address
	if parsed, err := netip.ParseAddrPort(address); err == nil {
		host = parsed.Addr().String()
	} else if name, port, ok := strings.Cut(address, ":"); ok && !strings.Contains(port, ":") {
		host = name
	}
	if strings.EqualFold(host, "localhost") || strings.EqualFold(host, "loopback") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || sharedNetwork.Contains(ip)
}

// Set is a console variable to set.
type Set struct {
	// Name is the variable's name.
	Name string
	// Value is the value to set.
	Value string
}

// change is a variable console text changes.
type change struct {
	// name is the variable's name.
	name string
	// value is the value the text asks for, when known is set. A toggle or an
	// increment asks for none.
	value string
	known bool
}

// changes finds the listed variables that console text sets, whether by name
// and value, toggle or incrementvar. The last change of a variable wins.
func changes(commands string, lookup func(name string) (ConVar, bool)) []change {
	var found []change
	add := func(c change) {
		if listed, ok := lookup(c.name); !ok || listed.Command {
			return
		}
		for i := range found {
			if strings.EqualFold(found[i].name, c.name) {
				found[i] = c
				return
			}
		}
		found = append(found, c)
	}
	for _, command := range split(commands) {
		name, rest := splitName(command)
		switch {
		case name == "" || rest == "":
		case strings.EqualFold(name, "toggle") || strings.EqualFold(name, "incrementvar"):
			target, _ := splitName(rest)
			add(change{name: target})
		default:
			add(change{name: name, value: unquote(rest), known: true})
		}
	}
	return found
}

// printedValue finds the value of the variable name in the lines its bare name
// printed: name = value, or "name" = "value" followed by its default.
func printedValue(lines []Line, name string) (string, bool) {
	plain, quoted := name+" = ", `"`+name+`" = "`
	for i := range lines {
		text := lines[i].Text
		if rest, ok := cutPrefixFold(text, plain); ok {
			return strings.TrimSpace(rest), true
		}
		if rest, ok := cutPrefixFold(text, quoted); ok {
			value, _, _ := strings.Cut(rest, `"`)
			return value, true
		}
	}
	return "", false
}

// cutPrefixFold is strings.CutPrefix without regard to case.
func cutPrefixFold(text, prefix string) (string, bool) {
	if len(text) < len(prefix) || !strings.EqualFold(text[:len(prefix)], prefix) {
		return text, false
	}
	return text[len(prefix):], true
}

// unknownCommand returns the name in the line the game prints for a command it
// does not have: Unknown command: name, or Unknown command 'name'!
func unknownCommand(text string) (string, bool) {
	rest, ok := strings.CutPrefix(text, "Unknown command")
	if !ok {
		return "", false
	}
	name := strings.Trim(strings.TrimRight(strings.TrimLeft(rest, ": "), "! "), "'")
	return name, name != ""
}

// sameValue reports whether two texts are the same value of a variable. The
// game prints numbers with more digits than it was given, and booleans as
// words.
func sameValue(a, b string) bool {
	x, okX := numeric(a)
	y, okY := numeric(b)
	if okX && okY {
		return math.Abs(x-y) <= 1e-4*max(1, math.Abs(x))
	}
	return strings.EqualFold(unquote(a), unquote(b))
}

// numeric reads a value as a number, with a boolean as 1 or 0.
func numeric(value string) (float64, bool) {
	value = unquote(value)
	switch {
	case strings.EqualFold(value, "true"):
		return 1, true
	case strings.EqualFold(value, "false"):
		return 0, true
	}
	parsed, err := strconv.ParseFloat(value, 64)
	return parsed, err == nil
}

// unquote removes the quotes around a console argument.
func unquote(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return value[1 : len(value)-1]
	}
	return value
}
