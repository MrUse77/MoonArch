#!/usr/bin/env bash
set -euo pipefail

# Behavioural test for the compositor half of slice S2 (machine facts):
# ~/.config/moonarch/settings.toml drives hyprland.lua, where an absent key
# means "use the default". The compositor config is executed by a real Lua
# interpreter against a recording stub (`hl` table + split-monitor-workspaces
# stub), and the recorded calls are asserted per fixture:
#   - no settings file          -> every default
#   - empty settings file       -> every default
#   - valid file with every key -> every configured value
#   - invalid values            -> every default + one warning each
#   - monitors declared         -> named monitor rules, no catch-all
# It also asserts that SHELL_WORKSPACES_PER_MONITOR is exported with the
# configured value and BEFORE the autostart block that launches the shell.
#
# If no Lua interpreter exists the suite falls back to a much weaker
# structural (grep-level) test and says so explicitly.

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
hyprland_lua="$repo_root/home/.config/hypr/hyprland.lua"
settings_toml="$repo_root/home/.config/moonarch/settings.toml"

pass_count=0
declare -A facts=()

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

assert_eq() {
    local expected="$1" got="$2" what="$3"
    if [[ "$got" != "$expected" ]]; then
        fail "$what: expected '$expected', got '$got'"
    fi
}

structural_test() {
    printf 'No Lua interpreter available (checked: lua, lua5.1, lua5.2, lua5.3, lua5.4, luajit).\n'
    printf 'Falling back to the WEAKER structural test: grep-level assertions only,\n'
    printf 'no fixture execution. Behavioural coverage is skipped.\n'
    grep -Fq 'moonarch/settings.toml' "$hyprland_lua" \
        || fail 'hyprland.lua does not read ~/.config/moonarch/settings.toml'
    grep -Eq 'local function fact\(' "$hyprland_lua" \
        || fail 'hyprland.lua has no fact(key, default) accessor'
    grep -Fq 'SHELL_WORKSPACES_PER_MONITOR' "$hyprland_lua" \
        || fail 'hyprland.lua does not export SHELL_WORKSPACES_PER_MONITOR'
    grep -Fq 'moonarch.warnings' "$hyprland_lua" \
        || fail 'hyprland.lua does not expose moonarch.warnings'
    grep -Fq 'workspace_count = workspaces_per_monitor' "$hyprland_lua" \
        || fail 'smw.setup does not use the workspaces_per_monitor fact'
    for key in gaps_in gaps_out workspaces_per_monitor kb_layout \
        touchpad_natural_scroll pointer_sensitivity pointer_accel_profile \
        gesture_fingers monitor_1; do
        grep -Eq "^\s*#\s*${key} =" "$settings_toml" \
            || fail "settings.toml does not document the key ${key} (commented, with default)"
    done
    printf 'PASS: structural (weak) test\n'
    pass_count=$((pass_count + 1))
    exit 0
}

LUA_BIN=""
for candidate in lua luajit lua5.4 lua5.3 lua5.2 lua5.1; do
    if command -v "$candidate" >/dev/null 2>&1; then
        LUA_BIN="$candidate"
        break
    fi
done
if [[ -z "$LUA_BIN" ]]; then
    structural_test
fi
printf 'Using Lua interpreter: %s\n' "$LUA_BIN"

# ---------------------------------------------------------------------------
# Lua harness: a recording stub for the `hl` API plus a stubbed
# split-monitor-workspaces module, then the observed facts as KEY=value lines.
# The smw stub reports no amount (nil), so the fallback literal at the bind
# loop is always exercised: it must be the configured value, not a hardcoded 5.
# ---------------------------------------------------------------------------
new_case() {
    case_dir="$(mktemp -d)"
    test_home="$case_dir/home"
    mkdir -p "$test_home/.config/moonarch" "$case_dir/plugins"

    cat > "$case_dir/plugins/split-monitor-workspaces.lua" <<'EOF'
-- Test stub for plugins.split-monitor-workspaces.
SMW_SETUP = nil
return {
	setup = function(options)
		if SMW_SETUP ~= nil then error("smw.setup called more than once") end
		SMW_SETUP = options
	end,
	get_amount_of_workspaces = function()
		-- The real plugin reports the count; nil exercises the fallback.
		return nil
	end,
	workspace = function() return "@smw.workspace@" end,
	move_to_workspace = function() return "@smw.move_to_workspace@" end,
}
EOF

    cat > "$case_dir/driver.lua" <<'EOF'
-- Runs the compositor config against a recording stub and prints the observed
-- facts as KEY=value lines for the bash assertions.
package.path = "./?.lua;./?/init.lua;" .. package.path

local hyprland_path = os.getenv("HYPRLAND_PATH")

local calls = {}
local sequence = 0
local env_export_seq, first_autostart_seq

local stub_names = {
	"monitor", "workspace_rule", "config", "env", "gesture", "bind",
	"curve", "animation", "window_rule", "on", "timer", "exec_cmd",
	"dispatch", "permission",
}

hl = {}
for _, name in ipairs(stub_names) do
	calls[name] = {}
	hl[name] = function(...)
		sequence = sequence + 1
		local entry = { seq = sequence, args = { ... } }
		table.insert(calls[name], entry)
		if name == "env" and entry.args[1] == "SHELL_WORKSPACES_PER_MONITOR"
			and env_export_seq == nil then
			env_export_seq = entry.seq
		end
		if name == "on" and first_autostart_seq == nil then
			first_autostart_seq = entry.seq
		end
	end
end

-- hl.dsp.* / hl.plugin.* are only used at load time to build bind arguments.
local function chain_stub()
	local t
	t = setmetatable({}, {
		__index = function() return t end,
		__call = function() return t end,
	})
	return t
end
hl.dsp = chain_stub()
hl.plugin = chain_stub()
hl.get_monitors = function() return {} end
hl.get_active_monitor = function() return nil end

SMW_SETUP = nil
dofile(hyprland_path)

local function dig(value, path)
	for part in path:gmatch("[^.]+") do
		if type(value) ~= "table" then return nil end
		value = value[part]
	end
	return value
end

local function config_fact(path)
	for _, entry in ipairs(calls.config) do
		local value = dig(entry.args[1], path)
		if value ~= nil then return value end
	end
	return "MISSING"
end

local function env_fact(key)
	for _, entry in ipairs(calls.env) do
		if entry.args[1] == key then return tostring(entry.args[2]) end
	end
	return "MISSING"
end

local function emit(key, value)
	print(key .. "=" .. tostring(value))
end

emit("GAPS_IN", config_fact("general.gaps_in"))
emit("GAPS_OUT", config_fact("general.gaps_out"))
emit("KB_LAYOUT", config_fact("input.kb_layout"))
emit("SENSITIVITY", config_fact("input.sensitivity"))
emit("ACCEL_PROFILE", config_fact("input.accel_profile"))
emit("NATURAL_SCROLL", config_fact("input.touchpad.natural_scroll"))

local ws_gesture_fingers = "MISSING"
for _, entry in ipairs(calls.gesture) do
	if type(entry.args[1]) == "table" and entry.args[1].action == "workspace" then
		ws_gesture_fingers = entry.args[1].fingers
	end
end
emit("GESTURE_FINGERS", ws_gesture_fingers)

emit("SMW_WORKSPACE_COUNT",
	SMW_SETUP and tostring(SMW_SETUP.workspace_count) or "MISSING")
emit("ENV_SHELL_WORKSPACES", env_fact("SHELL_WORKSPACES_PER_MONITOR"))
if env_export_seq ~= nil and first_autostart_seq ~= nil then
	emit("ENV_BEFORE_AUTOSTART", env_export_seq < first_autostart_seq and "1" or "0")
else
	emit("ENV_BEFORE_AUTOSTART", "MISSING")
end

emit("MONITOR_CALLS", #calls.monitor)
local empty_outputs = 0
for i, entry in ipairs(calls.monitor) do
	local rule = type(entry.args[1]) == "table" and entry.args[1] or {}
	emit("MONITOR_" .. i .. "_OUTPUT", rule.output or "MISSING")
	emit("MONITOR_" .. i .. "_MODE", rule.mode or "MISSING")
	emit("MONITOR_" .. i .. "_POSITION", rule.position or "MISSING")
	emit("MONITOR_" .. i .. "_SCALE", rule.scale or "MISSING")
	if rule.output == "" then empty_outputs = empty_outputs + 1 end
end
emit("MONITOR_EMPTY_OUTPUTS", empty_outputs)

local ws_binds = 0
for _, entry in ipairs(calls.bind) do
	if type(entry.args[1]) == "string" and entry.args[1]:match("^SUPER %+ %d+$") then
		ws_binds = ws_binds + 1
	end
end
emit("WS_BINDS", ws_binds)

if type(moonarch) == "table" and type(moonarch.warnings) == "table" then
	emit("WARNINGS", #moonarch.warnings)
	for i, warning in ipairs(moonarch.warnings) do
		emit("WARNING_" .. i, warning)
	end
else
	emit("WARNINGS", "MISSING")
end
EOF
}

run_case() {
    : > "$case_dir/facts.txt"
    (
        cd "$case_dir" &&
        HOME="$test_home" HYPRLAND_PATH="$hyprland_lua" "$LUA_BIN" "$case_dir/driver.lua"
    ) > "$case_dir/facts.txt" 2> "$case_dir/driver.err" \
        || { cat "$case_dir/driver.err" >&2; fail "driver failed while executing $hyprland_lua"; }
    facts=()
    while IFS='=' read -r key value; do
        facts[$key]="$value"
    done < "$case_dir/facts.txt"
}

get_fact() {
    # '-' (not ':-'): an empty recorded value is meaningful, e.g. the catch-all
    # monitor's empty output; only a missing key becomes MISSING.
    printf '%s' "${facts[$1]-MISSING}"
}

# ---------------------------------------------------------------------------
# Fixture 1: no settings file at all -> every default.
# ---------------------------------------------------------------------------
new_case
run_case
assert_eq "10"      "$(get_fact GAPS_IN)"              "no settings file: gaps_in default"
assert_eq "20"      "$(get_fact GAPS_OUT)"             "no settings file: gaps_out default"
assert_eq "5"       "$(get_fact SMW_WORKSPACE_COUNT)"  "no settings file: workspace_count default"
assert_eq "5"       "$(get_fact ENV_SHELL_WORKSPACES)" "no settings file: exported env default"
assert_eq "1"       "$(get_fact ENV_BEFORE_AUTOSTART)" "no settings file: env exported before autostart"
assert_eq "us,latam" "$(get_fact KB_LAYOUT)"           "no settings file: kb_layout default"
assert_eq "0"       "$(get_fact SENSITIVITY)"          "no settings file: pointer_sensitivity default"
assert_eq "flat"    "$(get_fact ACCEL_PROFILE)"        "no settings file: pointer_accel_profile default"
assert_eq "false"   "$(get_fact NATURAL_SCROLL)"       "no settings file: natural_scroll default"
assert_eq "3"       "$(get_fact GESTURE_FINGERS)"      "no settings file: gesture_fingers default"
assert_eq "1"       "$(get_fact MONITOR_CALLS)"        "no settings file: single catch-all monitor"
assert_eq ""        "$(get_fact MONITOR_1_OUTPUT)"     "no settings file: catch-all output is empty"
assert_eq "1"       "$(get_fact MONITOR_EMPTY_OUTPUTS)" "no settings file: no named monitor rules"
assert_eq "5"       "$(get_fact WS_BINDS)"             "no settings file: fallback workspace count default"
assert_eq "0"       "$(get_fact WARNINGS)"             "no settings file: no warnings"
printf 'PASS: absent settings file falls back to every default\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 2: empty settings file -> every default, no warnings.
# ---------------------------------------------------------------------------
new_case
: > "$test_home/.config/moonarch/settings.toml"
run_case
assert_eq "10"      "$(get_fact GAPS_IN)"              "empty file: gaps_in default"
assert_eq "20"      "$(get_fact GAPS_OUT)"             "empty file: gaps_out default"
assert_eq "5"       "$(get_fact SMW_WORKSPACE_COUNT)"  "empty file: workspace_count default"
assert_eq "5"       "$(get_fact ENV_SHELL_WORKSPACES)" "empty file: exported env default"
assert_eq "1"       "$(get_fact ENV_BEFORE_AUTOSTART)" "empty file: env exported before autostart"
assert_eq "us,latam" "$(get_fact KB_LAYOUT)"           "empty file: kb_layout default"
assert_eq "0"       "$(get_fact SENSITIVITY)"          "empty file: pointer_sensitivity default"
assert_eq "flat"    "$(get_fact ACCEL_PROFILE)"        "empty file: pointer_accel_profile default"
assert_eq "false"   "$(get_fact NATURAL_SCROLL)"       "empty file: natural_scroll default"
assert_eq "3"       "$(get_fact GESTURE_FINGERS)"      "empty file: gesture_fingers default"
assert_eq "1"       "$(get_fact MONITOR_CALLS)"        "empty file: single catch-all monitor"
assert_eq "1"       "$(get_fact MONITOR_EMPTY_OUTPUTS)" "empty file: no named monitor rules"
assert_eq "5"       "$(get_fact WS_BINDS)"             "empty file: fallback workspace count default"
assert_eq "0"       "$(get_fact WARNINGS)"             "empty file: no warnings"
printf 'PASS: empty settings file falls back to every default\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 3: valid file with every key -> every configured value.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
gaps_in = 12
gaps_out = 24
workspaces_per_monitor = 8
kb_layout = "de,ch"
touchpad_natural_scroll = true
pointer_sensitivity = 0.5
pointer_accel_profile = "adaptive"
gesture_fingers = 4
monitor_1 = "DP-1, 2560x1440@144, 0x0, 1"
monitor_2 = "HDMI-A-1, preferred, auto, 1.25"
EOF
run_case
assert_eq "12"      "$(get_fact GAPS_IN)"              "valid file: gaps_in applied"
assert_eq "24"      "$(get_fact GAPS_OUT)"             "valid file: gaps_out applied"
assert_eq "8"       "$(get_fact SMW_WORKSPACE_COUNT)"  "valid file: workspace_count applied"
assert_eq "8"       "$(get_fact ENV_SHELL_WORKSPACES)" "valid file: env exported with configured value"
assert_eq "1"       "$(get_fact ENV_BEFORE_AUTOSTART)" "valid file: env exported before autostart"
assert_eq "de,ch"   "$(get_fact KB_LAYOUT)"            "valid file: kb_layout applied"
assert_eq "0.5"     "$(get_fact SENSITIVITY)"          "valid file: pointer_sensitivity applied"
assert_eq "adaptive" "$(get_fact ACCEL_PROFILE)"       "valid file: pointer_accel_profile applied"
assert_eq "true"    "$(get_fact NATURAL_SCROLL)"       "valid file: natural_scroll applied"
assert_eq "4"       "$(get_fact GESTURE_FINGERS)"      "valid file: gesture_fingers applied"
assert_eq "2"       "$(get_fact MONITOR_CALLS)"        "valid file: two named monitor rules"
assert_eq "DP-1"    "$(get_fact MONITOR_1_OUTPUT)"     "valid file: monitor_1 output"
assert_eq "2560x1440@144" "$(get_fact MONITOR_1_MODE)" "valid file: monitor_1 mode"
assert_eq "0x0"     "$(get_fact MONITOR_1_POSITION)"   "valid file: monitor_1 position"
assert_eq "1"       "$(get_fact MONITOR_1_SCALE)"      "valid file: monitor_1 scale"
assert_eq "HDMI-A-1" "$(get_fact MONITOR_2_OUTPUT)"    "valid file: monitor_2 output"
assert_eq "preferred" "$(get_fact MONITOR_2_MODE)"     "valid file: monitor_2 mode"
assert_eq "auto"    "$(get_fact MONITOR_2_POSITION)"   "valid file: monitor_2 position"
assert_eq "1.25"    "$(get_fact MONITOR_2_SCALE)"      "valid file: monitor_2 scale"
assert_eq "0"       "$(get_fact MONITOR_EMPTY_OUTPUTS)" "valid file: catch-all replaced"
assert_eq "8"       "$(get_fact WS_BINDS)"             "valid file: fallback uses configured count"
assert_eq "0"       "$(get_fact WARNINGS)"             "valid file: no warnings"
printf 'PASS: valid settings file applies every configured value\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 4: invalid values -> default without raising, one warning each.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
gaps_in = abc
workspaces_per_monitor = zero
pointer_sensitivity = high
touchpad_natural_scroll = maybe
gesture_fingers = ""
kb_layout = ""
pointer_accel_profile = ""
monitor_1 = "DP-1"
EOF
run_case
assert_eq "10"      "$(get_fact GAPS_IN)"              "invalid values: gaps_in falls back"
assert_eq "5"       "$(get_fact SMW_WORKSPACE_COUNT)"  "invalid values: workspace_count falls back"
assert_eq "5"       "$(get_fact ENV_SHELL_WORKSPACES)" "invalid values: exported env falls back"
assert_eq "1"       "$(get_fact ENV_BEFORE_AUTOSTART)" "invalid values: env exported before autostart"
assert_eq "us,latam" "$(get_fact KB_LAYOUT)"           "invalid values: kb_layout falls back"
assert_eq "0"       "$(get_fact SENSITIVITY)"          "invalid values: pointer_sensitivity falls back"
assert_eq "flat"    "$(get_fact ACCEL_PROFILE)"        "invalid values: pointer_accel_profile falls back"
assert_eq "false"   "$(get_fact NATURAL_SCROLL)"       "invalid values: natural_scroll falls back"
assert_eq "3"       "$(get_fact GESTURE_FINGERS)"      "invalid values: gesture_fingers falls back"
assert_eq "1"       "$(get_fact MONITOR_CALLS)"        "invalid values: invalid monitor spec ignored"
assert_eq "1"       "$(get_fact MONITOR_EMPTY_OUTPUTS)" "invalid values: catch-all kept"
assert_eq "5"       "$(get_fact WS_BINDS)"             "invalid values: fallback default count"
assert_eq "8"       "$(get_fact WARNINGS)"             "invalid values: one warning per invalid key"
assert_eq "1"       "$(get_fact ENV_BEFORE_AUTOSTART)" "invalid values: env still exported"
printf 'PASS: invalid values fall back to defaults and warn, without raising\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 5: only monitors declared -> named rules replace the catch-all,
# everything else stays at its default; inline comments are tolerated.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
gaps_in = 14 # roomier
monitor_1 = "DP-1, preferred, auto, 1"
monitor_2 = "HDMI-A-1, 1920x1080@60, auto, 1"
EOF
run_case
assert_eq "14"      "$(get_fact GAPS_IN)"              "monitors only: inline comment stripped"
assert_eq "20"      "$(get_fact GAPS_OUT)"             "monitors only: untouched key keeps default"
assert_eq "2"       "$(get_fact MONITOR_CALLS)"        "monitors only: two named monitor rules"
assert_eq "DP-1"    "$(get_fact MONITOR_1_OUTPUT)"     "monitors only: monitor_1 output"
assert_eq "HDMI-A-1" "$(get_fact MONITOR_2_OUTPUT)"    "monitors only: monitor_2 output"
assert_eq "0"       "$(get_fact MONITOR_EMPTY_OUTPUTS)" "monitors only: catch-all replaced"
assert_eq "0"       "$(get_fact WARNINGS)"             "monitors only: no warnings"
printf 'PASS: declared monitors emit named rules and replace the catch-all\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 6 (defect clamp-a): workspaces_per_monitor = 0 must be clamped to 1
# (same 1..64 range the shell clamps in Workspaces.qml) and warned, and the
# clamped value must drive smw.setup, the env export and the bind loop.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
workspaces_per_monitor = 0
EOF
run_case
assert_eq "1" "$(get_fact SMW_WORKSPACE_COUNT)"  "ws=0: smw.setup gets the clamped value"
assert_eq "1" "$(get_fact ENV_SHELL_WORKSPACES)" "ws=0: env export gets the clamped value"
assert_eq "1" "$(get_fact WS_BINDS)"            "ws=0: bind loop uses the clamped value"
assert_eq "1" "$(get_fact WARNINGS)"            "ws=0: the clamp is warned"
assert_eq "settings.toml: workspaces_per_monitor = 0 is out of range 1..64, clamped to 1" \
    "$(get_fact WARNING_1)" "ws=0: clamp warning names the value and the range"
assert_eq "1" "$(get_fact ENV_BEFORE_AUTOSTART)" "ws=0: env still exported before autostart"
printf 'PASS: workspaces_per_monitor = 0 clamps to 1 with a warning\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 7 (defect clamp-b): workspaces_per_monitor = 200000 must be clamped
# to 64 and warned, instead of emitting 200000 Super binds.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
workspaces_per_monitor = 200000
EOF
run_case
assert_eq "64" "$(get_fact SMW_WORKSPACE_COUNT)"  "ws=200000: smw.setup gets the clamped value"
assert_eq "64" "$(get_fact ENV_SHELL_WORKSPACES)" "ws=200000: env export gets the clamped value"
assert_eq "64" "$(get_fact WS_BINDS)"            "ws=200000: bind loop uses the clamped value"
assert_eq "1" "$(get_fact WARNINGS)"             "ws=200000: the clamp is warned"
assert_eq "settings.toml: workspaces_per_monitor = 200000 is out of range 1..64, clamped to 64" \
    "$(get_fact WARNING_1)" "ws=200000: clamp warning names the value and the range"
printf 'PASS: workspaces_per_monitor = 200000 clamps to 64 with a warning\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 8 (clamp control): workspaces_per_monitor = 3 is inside the range,
# so it must pass through untouched and without a clamp warning.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
workspaces_per_monitor = 3
EOF
run_case
assert_eq "3" "$(get_fact SMW_WORKSPACE_COUNT)"  "ws=3: smw.setup gets the declared value"
assert_eq "3" "$(get_fact ENV_SHELL_WORKSPACES)" "ws=3: env export gets the declared value"
assert_eq "3" "$(get_fact WS_BINDS)"            "ws=3: bind loop uses the declared value"
assert_eq "0" "$(get_fact WARNINGS)"            "ws=3: no clamp warning for an in-range value"
printf 'PASS: in-range workspaces_per_monitor = 3 passes through untouched\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 9 (regression, refuter CRITICAL): Hyprland accepts optional fields
# after the scale (transform, mirror, vrr, bitdepth...). Such a spec must keep
# its named rule built from the first four fields, and the extras are reported
# instead of being dropped silently. Rejecting it loses the user's resolution,
# position and scale.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
monitor_1 = "DP-1, preferred, auto, 1, transform, 1"
EOF
run_case
assert_eq "1" "$(get_fact MONITOR_CALLS)"         "extra fields: one monitor call"
assert_eq "DP-1" "$(get_fact MONITOR_1_OUTPUT)"    "extra fields: the named rule is emitted"
assert_eq "0" "$(get_fact MONITOR_EMPTY_OUTPUTS)" "extra fields: no catch-all was needed"
assert_eq "1" "$(get_fact WARNINGS)"              "extra fields: the extras are reported"
assert_eq "settings.toml: monitor spec 'DP-1, preferred, auto, 1, transform, 1' carries fields after the scale; they stay in your file but are not applied by the Lua config" \
    "$(get_fact WARNING_1)" "extra fields: warning names the spec and what happens"
printf 'PASS: a monitor spec with extra fields keeps its rule and reports the extras\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 10 (defect monitor-b): an empty position is not a Hyprland spec ->
# rejected with a warning, no named rule, catch-all kept.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
monitor_1 = "DP-1, preferred, , 1"
EOF
run_case
assert_eq "1" "$(get_fact MONITOR_CALLS)"         "empty position: one monitor call"
assert_eq "" "$(get_fact MONITOR_1_OUTPUT)"        "empty position: the call is the catch-all"
assert_eq "1" "$(get_fact MONITOR_EMPTY_OUTPUTS)" "empty position: no named rule was emitted"
assert_eq "1" "$(get_fact WARNINGS)"              "empty position: the rejection warns"
printf 'PASS: a monitor spec with an empty position is rejected and keeps the catch-all\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 11 (defect monitor-c): a non-numeric scale must not be silently
# defaulted to 1 -> rejected with a warning, no named rule, catch-all kept.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
monitor_1 = "DP-1, preferred, auto, abc"
EOF
run_case
assert_eq "1" "$(get_fact MONITOR_CALLS)"         "scale abc: one monitor call"
assert_eq "" "$(get_fact MONITOR_1_OUTPUT)"        "scale abc: the call is the catch-all"
assert_eq "1" "$(get_fact MONITOR_EMPTY_OUTPUTS)" "scale abc: no named rule was emitted"
assert_eq "1" "$(get_fact WARNINGS)"              "scale abc: the rejection warns"
printf 'PASS: a monitor spec with a non-numeric scale is rejected and keeps the catch-all\n'
pass_count=$((pass_count + 1))

# ---------------------------------------------------------------------------
# Fixture 12 (defect monitor-d): monitor_1 invalid + monitor_2 valid. A typo
# in one line must not change the fate of the others: monitor_2 keeps its
# named rule AND the catch-all is kept (it autodetects everything not named,
# including the rejected monitor's output), so the session never has zero
# monitor rules and never depends on the invalid line.
# ---------------------------------------------------------------------------
new_case
cat > "$test_home/.config/moonarch/settings.toml" <<'EOF'
monitor_1 = "DP-1"
monitor_2 = "HDMI-A-1, preferred, auto, 1"
EOF
run_case
assert_eq "2" "$(get_fact MONITOR_CALLS)"         "partial rejection: named rule + catch-all"
assert_eq "HDMI-A-1" "$(get_fact MONITOR_1_OUTPUT)" "partial rejection: the valid rule is kept"
assert_eq "preferred" "$(get_fact MONITOR_1_MODE)"  "partial rejection: valid rule mode"
assert_eq "auto" "$(get_fact MONITOR_1_POSITION)"   "partial rejection: valid rule position"
assert_eq "1" "$(get_fact MONITOR_1_SCALE)"         "partial rejection: valid rule scale"
assert_eq "" "$(get_fact MONITOR_2_OUTPUT)"         "partial rejection: catch-all kept after the named rule"
assert_eq "1" "$(get_fact MONITOR_EMPTY_OUTPUTS)"  "partial rejection: exactly one catch-all"
assert_eq "1" "$(get_fact WARNINGS)"               "partial rejection: the rejected spec warns"
printf 'PASS: a partial rejection keeps both the valid rule and the catch-all\n'
pass_count=$((pass_count + 1))

printf 'All %s machine-facts cases passed (%s).\n' "$pass_count" "$LUA_BIN"
