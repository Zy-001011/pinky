package gateway

import "strings"

// remoteDevicePrefix is the id prefix the Windows (or other) GUI uses for
// a phone shown from another computer's Pinky. Those phones are not in
// this computer's Gateway, so phone_connect here cannot lease them.
const remoteDevicePrefix = "remote:"

// remoteDeviceHint is a clear error when an agent passes such an id to
// this computer's MCP. Empty means the ref is not a remote-mirror id.
func remoteDeviceHint(ref string) string {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(strings.ToLower(ref), remoteDevicePrefix) {
		return ""
	}
	return "That id names a phone shown from another computer's Pinky in this window. " +
		"This agent talks to this computer's MCP only, so it cannot lease that phone here. " +
		"Point the agent at the other computer's /mcp URL (Settings › Agents on the computer that holds the phone) and call phone_connect there."
}
