package gui

import (
	"fmt"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"fps-bridge/internal/config"
	"fps-bridge/internal/runner"
)

// portUI is the editable state of one source port on the Source ports screen.
type portUI struct {
	port    config.Port // name and config folder, kept as they were
	family  string
	show    widget.Bool
	path    widget.Editor
	args    widget.Editor
	env     widget.Editor
	compat  widget.Editor
	problem string
	famBtn  widget.Clickable
	rmBtn   widget.Clickable
}

func singleLine(text string) widget.Editor {
	e := widget.Editor{SingleLine: true}
	e.SetText(text)
	return e
}

// loadPorts builds the Source ports screen from the saved configuration.
func (u *ui) loadPorts() {
	u.portRows = nil
	for _, p := range u.c.Config().Ports {
		if runner.ProgramProblem(p.Path) != "" {
			continue // gone or not executable: not available on this device
		}
		u.portRows = append(u.portRows, newPortUI(p))
	}
	u.portStatus = ""
}

func newPortUI(p config.Port) *portUI {
	r := &portUI{port: p, family: p.Family}
	if r.family == "" {
		r.family = "PrBoom"
	}
	r.show.Value = !p.Hidden
	r.path, r.args, r.env, r.compat = singleLine(p.Path), singleLine(p.Args), singleLine(p.Env), singleLine(p.Compat)
	r.compat.Filter = "0123456789"
	r.problem = runner.ProgramProblem(p.Path)
	return r
}

func (r *portUI) config() config.Port {
	p := r.port
	p.Path = strings.TrimSpace(r.path.Text())
	p.Family = r.family
	p.Hidden = !r.show.Value
	p.Args = strings.TrimSpace(r.args.Text())
	p.Env = strings.TrimSpace(r.env.Text())
	p.Compat = strings.TrimSpace(r.compat.Text())
	return p
}

// savePorts stores the Source ports screen in the configuration.
func (u *ui) savePorts() error {
	ports := make([]config.Port, 0, len(u.portRows))
	for _, r := range u.portRows {
		ports = append(ports, r.config())
	}
	return u.c.Update(func(c *config.Config) { c.Ports = ports })
}

func (u *ui) loadLaunch() {
	l := u.c.Config().Launch
	num := func(n int) string {
		if n <= 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	u.lPrefix, u.lArgs, u.lEnv = singleLine(l.Prefix), singleLine(l.Args), singleLine(l.Env)
	u.lResX, u.lResY, u.lMonitor = singleLine(num(l.ResX)), singleLine(num(l.ResY)), singleLine(num(l.Monitor))
	for _, e := range []*widget.Editor{&u.lResX, &u.lResY, &u.lMonitor} {
		e.Filter = "0123456789"
	}
	u.lBools = [9]widget.Bool{}
	for i, v := range []bool{l.ShowFPS, l.PistolStart, l.FastMonsters, l.Respawn, l.Cheats, l.NoMonsters, l.NoMusic, l.NoSFX, l.NoSound} {
		u.lBools[i].Value = v
	}
}

func (u *ui) saveLaunch() error {
	atoi := func(e *widget.Editor) int { n, _ := strconv.Atoi(strings.TrimSpace(e.Text())); return n }
	l := config.Launch{
		Prefix: strings.TrimSpace(u.lPrefix.Text()), Args: strings.TrimSpace(u.lArgs.Text()), Env: strings.TrimSpace(u.lEnv.Text()),
		ResX: atoi(&u.lResX), ResY: atoi(&u.lResY), Monitor: atoi(&u.lMonitor),
		ShowFPS: u.lBools[0].Value, PistolStart: u.lBools[1].Value, FastMonsters: u.lBools[2].Value, Respawn: u.lBools[3].Value,
		Cheats: u.lBools[4].Value, NoMonsters: u.lBools[5].Value, NoMusic: u.lBools[6].Value, NoSFX: u.lBools[7].Value, NoSound: u.lBools[8].Value,
	}
	u.gameSet(config.GameDoom).args.SetText(l.Args) // the same, on the ports' pages
	return u.c.Update(func(c *config.Config) { c.Launch = l })
}

// handleScreens reacts to the buttons of the settings sub-screens.
func (u *ui) handleScreens(gtx layout.Context) {
	for u.portsNav.Clicked(gtx) {
		u.loadPorts()
		u.screen = screenPorts
	}
	for u.launchNav.Clicked(gtx) {
		u.loadLaunch()
		u.screen = screenLaunch
	}
	for u.importBtn.Clicked(gtx) {
		if err := u.saveSettings(); err != nil {
			u.setStatus = "Could not save: " + err.Error()
			continue
		}
		if err := u.c.ImportFromDoomRunner(); err != nil {
			u.setStatus = "Import failed: " + err.Error()
		} else {
			u.setStatus = "Imported ports, IWAD folder and presets from DoomRunnerPlus."
			u.loadSettings()
		}
	}
	if u.screen == screenPorts {
		for _, r := range u.portRows {
			for r.famBtn.Clicked(gtx) {
				next := 0
				for i, f := range runner.Families {
					if f == r.family {
						next = (i + 1) % len(runner.Families)
					}
				}
				r.family = runner.Families[next]
			}
		}
		for i := 0; i < len(u.portRows); i++ {
			if u.portRows[i].rmBtn.Clicked(gtx) {
				u.portRows = append(u.portRows[:i], u.portRows[i+1:]...)
				i--
			}
		}
		for u.allPorts.Clicked(gtx) {
			for _, r := range u.portRows {
				r.show.Value = true
			}
		}
		for u.noPorts.Clicked(gtx) {
			for _, r := range u.portRows {
				r.show.Value = false
			}
		}
		for u.applyPorts.Clicked(gtx) {
			if err := u.savePorts(); err != nil {
				u.portStatus = "Could not save: " + err.Error()
				continue
			}
			r, err := u.c.UpdateLauncherEntries()
			switch {
			case err != nil:
				u.portStatus = "Could not update launchers: " + err.Error()
			case r.Note != "":
				u.portStatus = r.Note
			default:
				u.portStatus = "Launchers now: " + strings.Join(r.Written, ", ")
				if len(r.Removed) > 0 {
					u.portStatus += ". Deleted: " + strings.Join(r.Removed, ", ")
				}
			}
		}
		for u.scanBtn.Clicked(gtx) {
			if err := u.savePorts(); err != nil {
				u.portStatus = "Could not save: " + err.Error()
				continue
			}
			added, err := u.c.ScanPorts()
			switch {
			case err != nil:
				u.portStatus = "Scan failed: " + err.Error()
			case len(added) == 0:
				u.portStatus = "No new source ports found."
			default:
				u.portStatus = "Added: " + strings.Join(added, ", ")
			}
			u.loadPorts2()
		}
		for u.addBtn.Clicked(gtx) {
			if err := u.savePorts(); err != nil {
				u.portStatus = "Could not save: " + err.Error()
				continue
			}
			if err := u.c.AddPort(u.addPath.Text()); err != nil {
				u.portStatus = "Could not add: " + err.Error()
			} else {
				u.portStatus = "Added."
				u.addPath.SetText("")
			}
			u.loadPorts2()
		}
		for u.screenDone.Clicked(gtx) {
			if err := u.savePorts(); err != nil {
				u.portStatus = "Could not save: " + err.Error()
				continue
			}
			u.loadSettings()
			u.screen = screenGames
		}
	}
	if u.screen == screenCrash {
		for u.screenDone.Clicked(gtx) {
			u.screen = screenPlay
		}
	}
	if u.screen == screenLaunch {
		for u.screenDone.Clicked(gtx) {
			if err := u.saveLaunch(); err != nil {
				u.setStatus = "Could not save: " + err.Error()
			} else {
				u.setStatus = "Launch settings saved. They apply when launcher files are created."
			}
			u.screen = screenGames
		}
	}
}

// loadPorts2 reloads the ports list but keeps the status message.
func (u *ui) loadPorts2() {
	status := u.portStatus
	u.loadPorts()
	u.portStatus = status
}

func (u *ui) check(b *widget.Bool, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		cb := material.CheckBox(u.th, b, text)
		cb.TextSize = unit.Sp(16 * u.scale)
		cb.Size = u.dp(28)
		return cb.Layout(gtx)
	}
}

func (u *ui) card(w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return widget.Border{Color: muted, Width: unit.Dp(1), CornerRadius: u.dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(u.dp(12)).Layout(gtx, w)
		})
	}
}

func (u *ui) editor(label, hint string, e *widget.Editor) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return u.editorRow(gtx, label, hint, e) }
}

// pathEditor is editor for a folder or a file, with the button that opens the browser.
func (u *ui) pathEditor(label, hint string, e *widget.Editor, ask pathAsk) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		b := u.clk(fmt.Sprintf("browse:%p", e))
		for b.Clicked(gtx) {
			u.browse(e, ask)
		}
		return u.pathRow(gtx, label, hint, e, func(part int, w layout.Widget) layout.Widget {
			if part == 0 {
				return w
			}
			return func(gtx layout.Context) layout.Dimensions {
				u.nav.auto++
				return u.focusable(gtx, autoZone+u.nav.auto, 0, b, nil, w)
			}
		}, b)
	}
}

func (u *ui) stack(children ...layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		fc := make([]layout.FlexChild, 0, 2*len(children))
		for i, c := range children {
			if i > 0 {
				fc = append(fc, layout.Rigid(layout.Spacer{Height: u.dp(8)}.Layout))
			}
			fc = append(fc, layout.Rigid(c))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, fc...)
	}
}

func (u *ui) doneRow(status string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.button(gtx, &u.screenDone, "Done", true, true) }),
			layout.Rigid(layout.Spacer{Width: u.dp(14)}.Layout),
			layout.Flexed(1, u.label(status, muted, 15)),
		)
	}
}

func (u *ui) portsView(gtx layout.Context) layout.Dimensions {
	rows := []layout.Widget{
		u.label("Source ports", u.theme.heading, 26),
		u.label("Only ports that exist on this device and are executable are listed. Tick the ones that should get their own entry under Choose launcher in couch-doom; the launcher files (<download folder>/launchers/<port>.json) of unticked ports are deleted. Arguments, environment and compatibility mode are added to presets launched with that port.", muted, 14),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.button(gtx, &u.allPorts, "Tick all", false, true) }),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.button(gtx, &u.noPorts, "Untick all", false, true)
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.button(gtx, &u.applyPorts, "Apply now (create / delete launcher files)", true, true)
				}),
			)
		},
	}
	for _, r := range u.portRows {
		r := r
		head := func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.check(&r.show, r.port.Name+"  (own launcher in couch-doom)")),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.button(gtx, &r.famBtn, "Family: "+r.family, false, true)
				}),
				layout.Rigid(layout.Spacer{Width: u.dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.button(gtx, &r.rmBtn, "Remove", false, true) }),
			)
		}
		parts := []layout.Widget{head, u.pathEditor("Program", "", &r.path, askProgram("Program of "+r.port.Name, nil))}
		if r.problem != "" {
			parts = append(parts, u.label("Not usable now: "+r.problem, red, 13))
		}
		parts = append(parts,
			u.editor("Extra arguments", "e.g. +vid_preferbackend 3", &r.args),
			u.editor("Environment (KEY=VALUE KEY2=VALUE2)", "", &r.env),
			u.editor("Compatibility mode (number; blank = keep)", "", &r.compat),
		)
		rows = append(rows, u.card(u.stack(parts...)))
	}
	if len(u.portRows) == 0 {
		rows = append(rows, u.label("No source ports yet. Press Scan this device, or add a program below.", muted, 15))
	}
	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return u.button(gtx, &u.scanBtn, "Scan this device", false, true)
		},
		u.pathEditor("Add a program by path", "/home/deck/Apps/uzdoom/uzdoom", &u.addPath, askProgram("Add a source port", func() { u.addBtn.Click() })),
		func(gtx layout.Context) layout.Dimensions {
			return u.button(gtx, &u.addBtn, "Add program", false, true)
		},
		u.doneRow(u.portStatus),
	)
	return u.list(&u.portList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: u.dp(12)}.Layout(gtx, rows[i])
	})
}

func (u *ui) launchView(gtx layout.Context) layout.Dimensions {
	rows := []layout.Widget{
		u.label("Launch settings", u.theme.heading, 26),
		u.label(fmt.Sprintf("Applied to the launcher files fps-bridge writes. Empty or unticked means: keep what is already there."), muted, 14),
		u.editor("Launch prefix (command put in front of the port)", "gamemoderun", &u.lPrefix),
		u.editor("Extra arguments for every launch", "", &u.lArgs),
		u.editor("Environment for every launch (KEY=VALUE KEY2=VALUE2)", "", &u.lEnv),
		u.editor("Resolution width (0 = default)", "1280", &u.lResX),
		u.editor("Resolution height (0 = default)", "800", &u.lResY),
		u.editor("Display number (blank = default)", "", &u.lMonitor),
	}
	for i, text := range []string{
		"Show the frame rate", "Pistol start (each map from scratch)", "Fast monsters", "Monsters respawn", "Allow cheats",
		"No monsters", "No music", "No sound effects", "No sound at all",
	} {
		rows = append(rows, u.check(&u.lBools[i], text))
	}
	rows = append(rows, u.doneRow(""))
	return u.list(&u.launchList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: u.dp(12)}.Layout(gtx, rows[i])
	})
}
