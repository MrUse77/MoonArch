-- #######################################################################################
-- HYPRLAND LUA CONFIG
-- Migrated from hyprland.conf — Hyprland 0.55+
-- Refer to https://wiki.hypr.land/Configuring/Start/
-- #######################################################################################

-- Please note not all available settings / options are set here.
-- For a full list, see the wiki

-- You can split this configuration into multiple files
-- Create your files separately and then require them like this:
-- require("myColors")

-- require("plugins.*") resolves against ~/.config/hypr because Hyprland already sets
-- package.path to "<config>/?.lua;<config>/?/init.lua", so no manual entry is needed.
local smw_ok, smw = pcall(require, "plugins.split-monitor-workspaces")

-------------------------------
---- MACHINE FACTS (S2) ----
-------------------------------

-- MoonArch machine facts (odd/tasks/machine-facts-1.0.md) live in
-- ~/.config/moonarch/settings.toml as flat `key = value` lines, where an
-- absent key means "use the default" (same rule as the shell's shell.json).
-- The reader mirrors the manifest.toml probe below: io.open + string.match;
-- Hyprland's Lua ships no TOML/JSON library and none is added here.
-- An invalid value falls back to the default instead of raising: a hard error
-- at config load would leave the session with no compositor config. Each
-- fallback is recorded in moonarch.warnings; a future `moonarch config status`
-- may report them (no CLI code reads this file yet).

moonarch = { warnings = {} }

local settings = {}
local settings_file = io.open(os.getenv("HOME") .. "/.config/moonarch/settings.toml", "r")
if settings_file then
	local settings_text = settings_file:read("*a")
	settings_file:close()
	for line in settings_text:gmatch("[^\r\n]+") do
		local key, raw = line:match("^%s*([%w_]+)%s*=%s*(.+)$")
		if key then
			raw = raw:match("^%s*(.-)%s*$")
			if raw:sub(1, 1) ~= '"' then -- strip inline comments only on unquoted values
				raw = raw:match("^(.-)%s*#.*$") or raw
				raw = raw:match("^%s*(.-)%s*$")
			end
			settings[key] = raw
		end
	end
end

-- fact("key", default): the settings value for key, coerced to the default's
-- type, or the default itself when the key is absent or its value is invalid.
local function fact(key, default)
	local raw = settings[key]
	if raw == nil then
		return default
	end
	local value
	if type(default) == "number" then
		value = tonumber(raw)
	elseif type(default) == "boolean" then
		if raw == "true" then
			value = true
		elseif raw == "false" then
			value = false
		end
	else
		value = raw:match('^"(.*)"$') or raw:match("^'(.*)'$") or raw
		if value == "" then
			value = nil
		end
	end
	if value == nil then
		table.insert(moonarch.warnings,
			"settings.toml: invalid value for '" .. key .. "' ('" .. raw .. "'), using the default")
		return default
	end
	return value
end

-- One key drives the workspace count on both sides: the compositor reads
-- workspaces_per_monitor and exports it for the shell, whose resolution order
-- is env -> setting -> default 5 (clamp 1..64). Exported here, BEFORE the
-- autostart block that launches the shell, so the shell already sees it.
local workspaces_per_monitor = fact("workspaces_per_monitor", 5)
-- An out-of-range value is a valid number but not a valid declaration: clamp
-- to the same 1..64 range the shell clamps in Workspaces.qml, warn, and let
-- the clamped value drive every consumer below (smw.setup, the env export and
-- the bind-loop fallback). Non-numeric values stay on fact()'s invalid path
-- (default + warning), never on this clamp.
if workspaces_per_monitor < 1 or workspaces_per_monitor > 64 then
	local clamped = math.max(1, math.min(64, workspaces_per_monitor))
	table.insert(moonarch.warnings,
		"settings.toml: workspaces_per_monitor = " .. workspaces_per_monitor
			.. " is out of range 1..64, clamped to " .. clamped)
	workspaces_per_monitor = clamped
end
hl.env("SHELL_WORKSPACES_PER_MONITOR", tostring(workspaces_per_monitor))

------------------
---- MONITORS ----
------------------

-- See https://wiki.hypr.land/Configuring/Basics/Monitors/
-- Declared monitors (monitor_1, monitor_2, ... in settings.toml, each a full
-- Hyprland spec string "output, mode, position[, scale]") become named monitor
-- rules, in order. A spec needs at least 3 comma-separated fields, a
-- non-empty output/mode/position, and — when present — a positive numeric
-- scale; anything else is rejected with a warning and emits no rule.
-- Hyprland also accepts optional fields after the scale (transform, mirror,
-- vrr...): those specs keep their rule, built from the first four fields, and
-- the extras are reported instead of being dropped.
-- Empty fields are split (not skipped) so a missing value cannot sneak by as
-- whitespace, and the scale is never silently defaulted.
local function monitor_rule(spec)
	local fields = {}
	for field in (spec .. ","):gmatch("(.-),") do
		fields[#fields + 1] = field:match("^%s*(.-)%s*$")
	end
	local scale = 1
	if fields[4] then
		scale = tonumber(fields[4])
	end
	if #fields < 3
		or fields[1] == "" or fields[2] == "" or fields[3] == ""
		or (fields[4] and (fields[4] == "" or scale == nil or scale <= 0)) then
		table.insert(moonarch.warnings,
			"settings.toml: invalid monitor spec '" .. spec .. "', monitor ignored")
		return nil
	end
	-- Hyprland accepts optional fields after the scale (transform, mirror, vrr,
	-- bitdepth...). Rejecting them would throw away a monitor that the user did
	-- declare, so the rule is built from the first four fields and the rest is
	-- reported instead of dropped silently.
	if #fields > 4 then
		table.insert(moonarch.warnings,
			"settings.toml: monitor spec '" .. spec .. "' carries fields after the scale; "
				.. "they stay in your file but are not applied by the Lua config")
	end
	return {
		output = fields[1],
		mode = fields[2],
		position = fields[3],
		scale = scale,
	}
end

local named_monitors = 0
local rejected_monitors = false
local monitor_index = 1
while settings["monitor_" .. monitor_index] do
	local spec = fact("monitor_" .. monitor_index, nil)
	local rule = spec and monitor_rule(spec)
	if rule then
		hl.monitor(rule)
		named_monitors = named_monitors + 1
	else
		rejected_monitors = true
	end
	monitor_index = monitor_index + 1
end

-- The catch-all guarantees the session always has at least one monitor rule:
-- it is kept unless EVERY declared monitor_N produced a valid rule. So it is
-- emitted when nothing was declared, when every spec was rejected, and after
-- any partial rejection — a typo in one line must not change the fate of the
-- others, and the catch-all (declared last, so first-match still favours the
-- named rules) autodetects whatever the named rules do not cover.
if named_monitors == 0 or rejected_monitors then
	hl.monitor({
		output = "",
		mode = "preferred",
		position = "auto",
		scale = 1,
	})
end

-- Workspaces are auto-created; explicit declarations are optional in Lua.
-- We keep them here for clarity.
hl.workspace_rule({ workspace = "1" })
hl.workspace_rule({ workspace = "2" })
hl.workspace_rule({ workspace = "3" })
hl.workspace_rule({ workspace = "4" })
hl.workspace_rule({ workspace = "5" })

-- split-monitor-workspaces Lua package: workspaces_per_monitor machine fact
if smw_ok then smw.setup({
	workspace_count = workspaces_per_monitor,
	keep_focused = 1,
	enable_notifications = 1,
	enable_persistent_workspaces = 1,
})
end

---------------------
---- MY PROGRAMS ----
---------------------

-- See https://wiki.hypr.land/Configuring/Basics/Variables/

-- Set programs that you use
local terminal = "ghostty"
local fileManager = "thunar"
local seleneIpc = "qs -c selene ipc call selene "

-------------------
---- AUTOSTART ----
-------------------

-- Autostart necessary processes (like notifications daemons, status bars, etc.)
-- Or execute your favorite apps at launch like this:

hl.on("hyprland.start", function()
	hl.exec_cmd("dbus-update-activation-environment --systemd WAYLAND_DISPLAY XDG_CURRENT_DESKTOP")
	hl.exec_cmd(
		"/usr/lib/hyprpolkitagent/hyprpolkitagent & hyprctl setcursor volantes_cursors 24 & qs -c selene & hyprsunset"
	)
	-- corectrl es opcional: sólo existe en una máquina cuyo install respondió AMD,
	-- así que no se arranca a ciegas como si el vendor del autor fuera el de todos.
	hl.exec_cmd("hyprpm reload -n & hyprpaper & (command -v corectrl >/dev/null 2>&1 && corectrl) & /usr/lib/xdg-desktop-portal-hyprland")
	-- Idle management; the pgrep guard keeps a config reload from spawning a second instance
	hl.exec_cmd("pgrep -x hypridle || hypridle")
end)

-------------------------------
---- ENVIRONMENT VARIABLES ----
-------------------------------

-- See https://wiki.hypr.land/Configuring/Advanced-and-Cool/Environment-variables/

hl.env("XCURSOR_SIZE", "24")
hl.env("HYPRCURSOR_SIZE", "24")
hl.env("XCURSOR_THEME", "volantes_cursors")

-- --- TOOLKITS BACKENDS ---
-- Forzar a GTK a usar Wayland, fallback a X11 si falla
hl.env("GDK_BACKEND", "wayland,x11,*")
-- Forzar a Qt a usar Wayland
hl.env("QT_QPA_PLATFORM", "wayland;xcb")
-- Forzar SDL (Juegos) a usar Wayland
hl.env("SDL_VIDEODRIVER", "wayland")
-- Forzar Clutter a usar Wayland
hl.env("CLUTTER_BACKEND", "wayland")

-- --- QT SPECIFICS ---
hl.env("QT_QPA_PLATFORMTHEME", "qt5ct")
hl.env("QT_WAYLAND_DISABLE_WINDOWDECORATION", "1")
hl.env("QT_AUTO_SCREEN_SCALE_FACTOR", "1")
hl.env("PATH", os.getenv("PATH") .. ":" .. os.getenv("HOME") .. "/.nix-profile/bin")

-- --- ELECTRON / CHROMIUM ---
-- Crítico para que VS Code, Discord, Chrome usen Wayland nativo
hl.env("ELECTRON_OZONE_PLATFORM_HINT", "auto")

hl.env("XDG_CURRENT_DESKTOP", "Hyprland")
hl.env("XDG_SESSION_TYPE", "wayland")
hl.env("XDG_SESSION_DESKTOP", "Hyprland")

-----------------------
----- PERMISSIONS -----
-----------------------

-- See https://wiki.hypr.land/Configuring/Advanced-and-Cool/Permissions/
-- Please note permission changes here require a Hyprland restart and are not applied on-the-fly
-- for security reasons

-- hl.config({
--   ecosystem = {
--     enforce_permissions = true,
--   },
-- })

-- hl.permission("/usr/(bin|local/bin)/grim", "screencopy", "allow")
-- hl.permission("/usr/(lib|libexec|lib64)/xdg-desktop-portal-hyprland", "screencopy", "allow")
-- hl.permission("/usr/(bin|local/bin)/hyprpm", "plugin", "allow")

-----------------------
---- LOOK AND FEEL ----
-----------------------

-- Refer to https://wiki.hypr.land/Configuring/Basics/Variables/

hl.config({
	general = {
		gaps_in = fact("gaps_in", 10),
		gaps_out = fact("gaps_out", 20),

		-- Match Waybar's thin, theme-colored outline.
		border_size = 1,

		-- Match Waybar's subtle 22% accent border.
		col = {
			active_border = "rgba(7aa2f738)",
			inactive_border = "rgba(41486838)",
		},

		-- Set to true to enable resizing windows by clicking and dragging on borders and gaps
		resize_on_border = true,
		extend_border_grab_area = 8,

		-- Please see https://wiki.hypr.land/Configuring/Advanced-and-Cool/Tearing/ before you turn this on
		allow_tearing = true,

		layout = "dwindle",
	},

	decoration = {
		rounding = 14,
		rounding_power = 10,

		-- Change transparency of focused and unfocused windows
		active_opacity = 0.9,
		inactive_opacity = 0.5,

		-- Match Waybar's soft black shadow: 18px range and 35% opacity.
		shadow = {
			enabled = true,
			range = 18,
			render_power = 3,
			color = 0x59000000,
		},

		-- https://wiki.hypr.land/Configuring/Advanced-and-Cool/Blur/
		blur = {
			enabled = true,
			size = 4,
			passes = 4,
			new_optimizations = true,
			vibrancy = 0.1696,
		},
	},

	-- https://wiki.hypr.land/Configuring/Advanced-and-Cool/Animations/
	animations = {
		enabled = true,
	},
})

-- MoonArch theme colors override these defaults when available.
-- The Lua fragment returns a partial config table containing general.col.
local theme_path = os.getenv("HOME") .. "/.local/share/moonarch/themes/current/hyprland.lua"
local theme_file = io.open(theme_path, "r")
if theme_file then
	theme_file:close()
	local loaded, theme_config = pcall(dofile, theme_path)
	if loaded and type(theme_config) == "table" then
		hl.config(theme_config)
	end
end

-- The Tokyo Night bundle is intentionally immutable. Its legacy Hyprland border
-- aliases predate the shared Waybar palette, so align the active consumer here
-- without changing the bundle or affecting other selectable themes.
-- The active theme id comes from the bundle manifest: the previous readlink probe
-- forked a subprocess on every config load, including reloads.
local theme_link = os.getenv("HOME") .. "/.local/share/moonarch/themes/current"
local active_theme
local theme_manifest = io.open(theme_link .. "/manifest.toml", "r")
if theme_manifest then
	local manifest = theme_manifest:read("*a")
	theme_manifest:close()
	active_theme = manifest and manifest:match('id%s*=%s*"([^"]+)"')
end

if active_theme == "tokyo-night" then
	hl.config({
		general = {
			col = {
				active_border = "rgba(7aa2f738)",
				inactive_border = "rgba(41486838)",
			},
		},
	})
end

-- Default animation curves, see https://wiki.hypr.land/Configuring/Advanced-and-Cool/Animations/
hl.curve("easeOutQuint", { type = "bezier", points = { { 0.23, 1 }, { 0.32, 1 } } })
hl.curve("smooth", { type = "bezier", points = { { 0.5, 0 }, { 0.5, 1 } } })
hl.curve("overshot", { type = "bezier", points = { { 0.13, 0.99 }, { 0.29, 1.05 } } })
hl.curve("ease", { type = "bezier", points = { { 0.25, 0.1 }, { 0.25, 1 } } })

-- Animation definitions
hl.animation({ leaf = "global", enabled = true, speed = 10, bezier = "default" })
hl.animation({ leaf = "windows", enabled = true, speed = 4.5, bezier = "smooth" })
hl.animation({ leaf = "windowsIn", enabled = true, speed = 5, bezier = "overshot", style = "popin 85%" })
hl.animation({ leaf = "windowsOut", enabled = true, speed = 5, bezier = "smooth", style = "popin 85%" })
hl.animation({ leaf = "windowsMove", enabled = true, speed = 4.5, bezier = "ease" })
hl.animation({ leaf = "fadeIn", enabled = true, speed = 3.5, bezier = "smooth" })
hl.animation({ leaf = "fadeOut", enabled = true, speed = 3, bezier = "smooth" })
hl.animation({ leaf = "fade", enabled = true, speed = 4, bezier = "smooth" })
hl.animation({ leaf = "fadeSwitch", enabled = true, speed = 4, bezier = "smooth" })
hl.animation({ leaf = "fadeDim", enabled = true, speed = 4, bezier = "smooth" })
hl.animation({ leaf = "fadeShadow", enabled = true, speed = 4, bezier = "smooth" })
hl.animation({ leaf = "fadePopups", enabled = true, speed = 4, bezier = "smooth" })
hl.animation({ leaf = "fadePopupsIn", enabled = true, speed = 3.5, bezier = "smooth" })
hl.animation({ leaf = "fadePopupsOut", enabled = true, speed = 2.5, bezier = "smooth" })
hl.animation({ leaf = "layers", enabled = true, speed = 4, bezier = "easeOutQuint" })
hl.animation({ leaf = "layersIn", enabled = true, speed = 6, bezier = "easeOutQuint", style = "fade" })
hl.animation({ leaf = "layersOut", enabled = true, speed = 4, bezier = "easeOutQuint", style = "fade" })
hl.animation({ leaf = "fadeLayersIn", enabled = true, speed = 5, bezier = "smooth" })
hl.animation({ leaf = "fadeLayersOut", enabled = true, speed = 3, bezier = "smooth" })
hl.animation({ leaf = "border", enabled = true, speed = 6, bezier = "smooth" })
hl.animation({ leaf = "borderangle", enabled = true, speed = 6, bezier = "smooth" })
hl.animation({ leaf = "workspaces", enabled = true, speed = 4.5, bezier = "ease", style = "slide" })
hl.animation({ leaf = "workspacesIn", enabled = true, speed = 4, bezier = "ease", style = "slide" })
hl.animation({ leaf = "workspacesOut", enabled = true, speed = 4, bezier = "ease", style = "slide" })
hl.animation({ leaf = "specialWorkspace", enabled = true, speed = 4.5, bezier = "ease", style = "slidefade 15%" })
hl.animation({ leaf = "specialWorkspaceIn", enabled = true, speed = 4, bezier = "ease", style = "slidefade 15%" })
hl.animation({ leaf = "specialWorkspaceOut", enabled = true, speed = 4, bezier = "ease", style = "slidefade 15%" })

-- Ref https://wiki.hypr.land/Configuring/Basics/Workspace-Rules/
-- "Smart gaps" / "No gaps when only"
-- uncomment all if you wish to use that.
-- hl.workspace_rule({ workspace = "w[tv1]", gaps_out = 0, gaps_in = 0 })
-- hl.workspace_rule({ workspace = "f[1]",   gaps_out = 0, gaps_in = 0 })
-- hl.window_rule({
--     name  = "no-gaps-wtv1",
--     match = { float = false, workspace = "w[tv1]" },
--     border_size = 0,
--     rounding    = 0,
-- })
-- hl.window_rule({
--     name  = "no-gaps-f1",
--     match = { float = false, workspace = "f[1]" },
--     border_size = 0,
--     rounding    = 0,
-- })

-- See https://wiki.hypr.land/Configuring/Layouts/Dwindle-Layout/ for more
hl.config({
	dwindle = {
		-- pseudotile = true, -- Master switch for pseudotiling. Enabling is bound to mainMod + P below
		preserve_split = true, -- You probably want this
	},
})

-- See https://wiki.hypr.land/Configuring/Layouts/Master-Layout/ for more
hl.config({
	master = {
		new_status = "master",
	},
})

----------------
----  MISC  ----
----------------

hl.config({
	misc = {
		force_default_wallpaper = 0, -- Set to 0 or 1 to disable the anime mascot wallpapers
		disable_hyprland_logo = false, -- If true disables the random hyprland logo / anime girl background. :(
	},
	render = {
		direct_scanout = false,
	},
})

---------------
---- INPUT ----
---------------

hl.config({
	input = {
		kb_layout = fact("kb_layout", "us,latam"),
		kb_variant = "",
		kb_model = "",
		kb_options = "",
		kb_rules = "",

		follow_mouse = 1,

		sensitivity = fact("pointer_sensitivity", 0), -- -1.0 - 1.0, 0 means no modification.
		accel_profile = fact("pointer_accel_profile", "flat"),

		touchpad = {
			natural_scroll = fact("touchpad_natural_scroll", false),
		},
	},
})

-- Gestures
hl.gesture({
	fingers = fact("gesture_fingers", 3),
	direction = "horizontal",
	action = "workspace",
})
hl.gesture({
	fingers = 4,
	direction = "down",
	mod = "ALT",
	action = "close",
})
hl.gesture({
	fingers = 3,
	direction = "up",
	mod = "SUPER",
	action = "cursor_zoom",
	zoom_level = "1.5",
})

-- Example per-device config
-- See https://wiki.hypr.land/Configuring/Advanced-and-Cool/Devices/ for more

---------------------
---- KEYBINDINGS ----
---------------------

-- See https://wiki.hypr.land/Configuring/Basics/Binds/
local mainMod = "SUPER" -- Sets "Windows" key as main modifier

-- Example binds, see https://wiki.hypr.land/Configuring/Basics/Binds/ for more
hl.bind(mainMod .. " + Return", hl.dsp.exec_cmd(terminal))
-- Super+Shift+Return abre ghostty SIN herdr. El config principal de ghostty
-- lo arranca como `command`, así que esta atajada usa el mismo config limpio
-- que ya se usa para las sesiones sueltas (yazi y sudo yazi).
hl.bind(mainMod .. " + SHIFT + Return", hl.dsp.exec_cmd("ghostty --config-file=" .. os.getenv("HOME") .. "/.config/ghostty/config-clean"))
hl.bind(mainMod .. " + Q", hl.dsp.window.close())
hl.bind(mainMod .. " + SHIFT + Q", hl.dsp.exit())
hl.bind(mainMod .. " + E", hl.dsp.exec_cmd(fileManager))
hl.bind(mainMod .. " + V", hl.dsp.window.float({ action = "toggle" }))
hl.bind(mainMod .. " + M", hl.dsp.exec_cmd(seleneIpc .. "openApps"))
hl.bind(mainMod .. " + Tab", hl.dsp.exec_cmd(seleneIpc .. "openWindows"))
hl.bind(mainMod .. " + R", hl.dsp.exec_cmd(seleneIpc .. "openRun"))
hl.bind(mainMod .. " + SHIFT + X", hl.dsp.exec_cmd(seleneIpc .. "togglePower"))
hl.bind(mainMod .. " + P", hl.dsp.window.pseudo()) -- dwindle
-- hl.bind(mainMod .. " + J",           hl.dsp.layout("togglesplit")) -- dwindle
hl.bind(mainMod .. " + F", hl.dsp.window.fullscreen())
-- hl.bind(mainMod .. " + T",           hl.dsp.layout("togglesplit"))
hl.bind(mainMod .. " + Space", hl.dsp.exec_cmd("hyprctl switchxkblayout current next"))
hl.bind("PRINT", hl.dsp.exec_cmd("hyprshot -m region --clipboard-only"))
hl.bind(mainMod .. " + ALT + L", hl.dsp.exec_cmd("hyprlock")) -- moved off SHIFT+L, which now moves windows
hl.bind(
	mainMod .. " + Y",
	hl.dsp.exec_cmd("ghostty --config-file=" .. os.getenv("HOME") .. "/.config/ghostty/config-clean -e yazi")
)
hl.bind(
	"SUPER + SHIFT + Y",
	hl.dsp.exec_cmd("ghostty --config-file=" .. os.getenv("HOME") .. "/.config/ghostty/config-clean -e sudo yazi")
)

-- MoonArch theme selector, using Selene's validated searchable picker.
hl.bind(mainMod .. " + SHIFT + T", hl.dsp.exec_cmd(seleneIpc .. "openThemes"))
hl.bind(mainMod .. " + N", hl.dsp.exec_cmd(seleneIpc .. "toggleDashboard")) -- Control center Selene

-- Move focus with mainMod + arrow keys
hl.bind(mainMod .. " + left", hl.dsp.focus({ direction = "left" }))
hl.bind(mainMod .. " + right", hl.dsp.focus({ direction = "right" }))
hl.bind(mainMod .. " + up", hl.dsp.focus({ direction = "up" }))
hl.bind(mainMod .. " + down", hl.dsp.focus({ direction = "down" }))

-- Switch workspaces with mainMod + [1-N]: Nth workspace of the FOCUSED monitor.
-- N comes from split-monitor-workspaces, so it survives a workspace_count or monitor change.
local ws_count = smw_ok and smw.get_amount_of_workspaces() or workspaces_per_monitor
for i = 1, ws_count do
	local key = tostring(i)
	if key == "10" then key = "0" end -- 10 maps to key 0 if a monitor ever holds 10
	if smw_ok then
		hl.bind(mainMod .. " + " .. key, smw.workspace(key))
		hl.bind(mainMod .. " + SHIFT + " .. key, smw.move_to_workspace(key))
	else
		hl.bind(mainMod .. " + " .. key, hl.dsp.focus({ workspace = i }))
		hl.bind(mainMod .. " + SHIFT + " .. key, hl.dsp.window.move({ workspace = i }))
	end
end
-- mainMod + 6-0 stay deliberately free: the digits only address the focused monitor.

-- Additional workspace navigation, all of it relative to the focused monitor.
--   h / l : previous / next workspace INSIDE the focused monitor (wraps around).
--   SHIFT + h / l : send the ACTIVE WINDOW to that same workspace and follow it.
if smw_ok then
	hl.bind(mainMod .. " + h", smw.workspace("-1"))
	hl.bind(mainMod .. " + l", smw.workspace("+1"))
	hl.bind(mainMod .. " + SHIFT + h", smw.move_to_workspace("-1"))
	hl.bind(mainMod .. " + SHIFT + l", smw.move_to_workspace("+1"))
else
	hl.bind(mainMod .. " + h", hl.dsp.focus({ workspace = "e-1" }))
	hl.bind(mainMod .. " + l", hl.dsp.focus({ workspace = "e+1" }))
	-- SHIFT + h / l need the plugin for relative moves; without it they stay unbound.
end

-- Neighbouring monitor in hl.get_monitors() order, wrapping around. Resolved on every
-- keypress (never at load time) and with no monitor name or range size hardcoded.
local function neighbour_monitor(step)
	local monitors = hl.get_monitors()
	local total = #monitors
	if total < 2 then return nil end
	local current = hl.get_active_monitor()
	for i, monitor in ipairs(monitors) do
		if current and monitor.id == current.id then
			return monitors[((i - 1 + step) % total) + 1]
		end
	end
	return nil
end

-- Runs `dispatch(name)` with the workspace the neighbouring monitor is already showing.
local function on_neighbour_workspace(step, dispatch)
	return function()
		local target = neighbour_monitor(step)
		local workspace = target and target.active_workspace
		if workspace then
			hl.dispatch(dispatch(workspace.name))
		end
	end
end

--   j / k : move FOCUS to the previous / next monitor, landing on the workspace that
--           monitor is already showing. No workspace gets switched.
hl.bind(mainMod .. " + j", on_neighbour_workspace(-1,
	function(name) return hl.dsp.focus({ workspace = name }) end))
hl.bind(mainMod .. " + k", on_neighbour_workspace(1,
	function(name) return hl.dsp.focus({ workspace = name }) end))

--   SHIFT + j / k : send the ACTIVE WINDOW to that same workspace and follow it there.
hl.bind(mainMod .. " + SHIFT + j", on_neighbour_workspace(-1,
	function(name) return hl.dsp.window.move({ workspace = name }) end))
hl.bind(mainMod .. " + SHIFT + k", on_neighbour_workspace(1,
	function(name) return hl.dsp.window.move({ workspace = name }) end))


-- Example special workspace (scratchpad)
hl.bind(mainMod .. " + S", hl.dsp.workspace.toggle_special("magic"))
hl.bind(mainMod .. " + SHIFT + S", hl.dsp.window.move({ workspace = "special:magic" }))

-- Scroll through existing workspaces with mainMod + scroll
hl.bind(mainMod .. " + mouse_down", hl.dsp.focus({ workspace = "e+1" }))
hl.bind(mainMod .. " + mouse_up", hl.dsp.focus({ workspace = "e-1" }))

-- Move/resize windows with mainMod + LMB/RMB and dragging
hl.bind(mainMod .. " + mouse:272", hl.dsp.window.drag(), { mouse = true })
hl.bind(mainMod .. " + mouse:273", hl.dsp.window.resize(), { mouse = true })

-- Modo Estudio (Todo normal)
hl.bind(
	mainMod .. " + F1",
	hl.dsp.exec_cmd(
		'hyprctl keyword monitor "DP-2, 1920x1080@60, auto, 1" && hyprctl keyword monitor "HDMI-A-1, 1920x1080@60, auto, 1"'
	)
)

-- Modo CS2 (Principal estirado, Secundario se mantiene a la derecha)
hl.bind(
	mainMod .. " + F2",
	hl.dsp.exec_cmd(
		'hyprctl keyword monitor "DP-2, 1440x1080@60, auto, 1" && hyprctl keyword monitor "HDMI-A-1, 1920x1080@60, auto, 1"'
	)
)

-- Laptop multimedia keys for volume and LCD brightness
hl.bind(
	"XF86AudioRaiseVolume",
	hl.dsp.exec_cmd("wpctl set-volume -l 1 @DEFAULT_AUDIO_SINK@ 5%+"),
	{ locked = true, repeating = true }
)
hl.bind(
	"XF86AudioLowerVolume",
	hl.dsp.exec_cmd("wpctl set-volume @DEFAULT_AUDIO_SINK@ 5%-"),
	{ locked = true, repeating = true }
)
hl.bind(
	"XF86AudioMute",
	hl.dsp.exec_cmd("wpctl set-mute @DEFAULT_AUDIO_SINK@ toggle"),
	{ locked = true, repeating = true }
)
hl.bind(
	"XF86AudioMicMute",
	hl.dsp.exec_cmd("wpctl set-mute @DEFAULT_AUDIO_SOURCE@ toggle"),
	{ locked = true, repeating = true }
)
hl.bind("XF86MonBrightnessUp", hl.dsp.exec_cmd("brightnessctl -e4 -n2 set 5%+"), { locked = true, repeating = true })
hl.bind("XF86MonBrightnessDown", hl.dsp.exec_cmd("brightnessctl -e4 -n2 set 5%-"), { locked = true, repeating = true })

-- Media transport goes through Selene's IPC, which already resolves the MPRIS
-- selection and its capability guards. No playerctl binary is needed anywhere.
hl.bind("XF86AudioNext",  hl.dsp.exec_cmd("qs -c selene ipc call selene mediaNext"),      { locked = true })
hl.bind("XF86AudioPause", hl.dsp.exec_cmd("qs -c selene ipc call selene mediaPlayPause"), { locked = true })
hl.bind("XF86AudioPlay",  hl.dsp.exec_cmd("qs -c selene ipc call selene mediaPlayPause"), { locked = true })
hl.bind("XF86AudioPrev",  hl.dsp.exec_cmd("qs -c selene ipc call selene mediaPrev"),      { locked = true })

--------------------------------
---- WINDOWS AND WORKSPACES ----
--------------------------------

-- See https://wiki.hypr.land/Configuring/Basics/Window-Rules/
-- See https://wiki.hypr.land/Configuring/Basics/Workspace-Rules/

-- Brave browser: override opacity
hl.window_rule({
	name = "brave-opacity",
	match = { class = "brave-browser" },
	opacity = "1 1",
})

-- YT Music: override opacity
hl.window_rule({
	name = "yt-music-opacity",
	match = { class = "com.github.th_ch.youtube_music" },
	opacity = "0.9 0.9",
})

-- Float file dialogs
hl.window_rule({
	name = "float-dialogs",
	match = { title = "(?i)(confirmaci[oó]n|abrir archivo)" },
	float = true,
})

-- MPV fullscreen
hl.window_rule({
	name = "mpv-fullscreen",
	match = { class = "mpv" },
	fullscreen = true,
})

-- CS2 immediate fullscreen
hl.window_rule({
	name = "cs2-fullscreen",
	match = { class = "cs2" },
	fullscreen = true,
})

-- Discord: allow input and focus
hl.window_rule({
	name = "discord-focus",
	match = { class = "discord" },
	allows_input = true,
	focus_on_activate = true,
})

-- Pavucontrol float
hl.window_rule({
	name = "pavucontrol-float",
	match = { class = "org.pulseaudio.pavucontrol" },
	float = true,
})

-- Ueberzugpp float
hl.window_rule({
	name = "ueberzugpp-float",
	match = { class = "^(ueberzugpp_)(.*)$" },
	float = true,
})

-- Kitty float
hl.window_rule({
	name = "kitty-float",
	match = { class = "kitty" },
	float = true,
})

-- YT Music opacity via class match (legacy duplicate rule kept for compatibility)
hl.window_rule({
	name = "yt-music-class-opacity",
	match = { class = "com.github.th_ch.youtube_music" },
	opacity = "0.9 0.9",
})

-- Updating system window
hl.window_rule({
	name = "updating-system",
	match = { title = "UPDATING_SYSTEM" },
	float = true,
	center = true,
	size = "800 500",
})

-----------------------
----- XWAYLAND --------
-----------------------

hl.config({
	xwayland = {
		force_zero_scaling = true,
	},
})

-----------------------------
----- PLUGINS (phase 3) -----
-----------------------------

    -- Binary plugin option keys are intentionally not configured here.
    -- The installed plugin versions do not register these keys in Lua, so
    -- hl.config({ plugin = ... }) produces runtime unknown-config-key warnings.
    -- Optional Lua helpers below remain guarded with pcall and are harmless when
    -- the corresponding plugin is unavailable or does not expose the helper API.

-- Plugin helpers are deferred until after hyprpm has had a chance to load the
-- plugins during hyprland.start. Missing or incompatible helpers are ignored so
-- an optional plugin cannot prevent Hyprland from starting.
local function call_plugin_helper(plugin_name, helper_name, options)
	pcall(function()
		local plugin = hl.plugin[plugin_name]
		local helper = plugin and plugin[helper_name]
		if type(helper) == "function" then
			helper(options)
		end
	end)
end

local function register_plugin_helpers()
	-- vkfix-app is repeated in the legacy config, so use the plugin's Lua helper.
	call_plugin_helper("csgo_vulkan_fix", "vkfix_app", {
		app = "cs2",
		w = 1584,
		h = 1080,
	})
	call_plugin_helper("csgo_vulkan_fix", "vkfix_app", {
		app = "steam_app_2427520",
		w = 1920,
		h = 1080,
	})

	-- hyprbars-button is also repeated, so register each button with its helper.
	call_plugin_helper("hyprbars", "add_button", {
		bg_color = "rgb(ff4040)",
		fg_color = "rgb(ffffff)",
		size = 10,
		icon = "󰖭",
		action = "hyprctl dispatch killactive",
	})
	call_plugin_helper("hyprbars", "add_button", {
		bg_color = "rgb(eeee11)",
		fg_color = "rgb(ffffff)",
		size = 10,
		icon = "",
		action = "hyprctl dispatch fullscreen 1",
	})
end

hl.on("hyprland.start", function()
	-- The one-shot timer runs after the start hook's asynchronous hyprpm reload.
	hl.timer(register_plugin_helpers, { timeout = 5000, type = "oneshot" })
end)
