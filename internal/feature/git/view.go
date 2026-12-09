package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/alert"
	"github.com/vivaui/viva/ui/empty"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/kit/backup"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 页面 tab 索引。
const (
	tabGit = iota
	tabKeys
	tabSSH
	tabBackups
)

// Deps 是 Git 与 SSH 页的依赖。
type Deps struct {
	I18n *kit.I18n
	// Backups 是通用文件快照；为 nil 时所有写操作都会被拒绝。
	Backups *backup.Store
	// HomeDir 是 ~ 的替代（测试用）；为空时用系统用户目录。
	HomeDir string
	// Runner 是命令执行器；为空时用真实 os/exec。
	Runner Runner
	// Invalidate 请求重绘；可为 nil（测试）。
	Invalidate func()
}

// Feature 是 Git 与 SSH 页。字段只在窗口线程读写。
type Feature struct {
	deps Deps
	app  *vivaapp.Application

	tab    int
	loaded bool
	busy   atomic.Bool

	// Git。
	git         gitState
	gitForm     gitForm
	gitSaveOpen bool
	gitPending  []keyChange

	// SSH 密钥。
	keys       []sshKey
	agent      agentState
	keyList    ui.ListState
	genOpen    bool
	genName    string
	genComment string
	genPass    string
	genType    string
	genBits    int
	genErr     string
	quickOpen  bool
	quickErr   string
	batchOpen  bool
	batchErr   string
	delOpen    bool
	delTarget  sshKey
	delTyped   string
	delErr     string
	privOpen   bool
	privTarget sshKey
	privText   string
	privErr    string

	// SSH 配置。
	ssh            *sshConfig
	sshSelected    int
	sshNew         bool
	sshDraft       sshDraft
	sshList        ui.ListState
	sshRawMode     bool
	sshRawText     string
	sshDeleteOpen  bool
	sshOutputOpen  bool
	sshOutputTitle string
	sshOutput      string
	sshTesting     bool
	aliasOpen      bool
	aliasInput     string
	aliasURL       string
	aliasFull      string
	aliasCommand   string

	// 备份。
	backups       []backup.Entry
	backupList    ui.ListState
	restoreOpen   bool
	restoreTarget backup.Entry

	// 错误与反馈。
	err        string
	toaster    ui.Toaster
	notice     *alert.Alert
	needReload bool
}

// New 构造页面。
func New(d Deps) *Feature {
	return &Feature{deps: d, notice: alert.New(), genType: "ed25519", genBits: 4096}
}

// ID 返回稳定标识，与侧栏导航项一致。
func (f *Feature) ID() string { return "git" }

// Title 返回页面标题。
func (f *Feature) Title() string { return f.deps.I18n.T("nav.git") }

// TopBar 隐藏外壳顶栏：Git 页自带配置分区标题。
func (f *Feature) TopBar() kit.TopBar { return kit.TopBar{Hidden: true} }

// OnShow 在页面被切到时刷新一次。
func (f *Feature) OnShow() {
	if f.loaded {
		f.reload()
	}
}

// OnHide 在页面被切走时什么也不做。
func (f *Feature) OnHide() {}

// View 声明整页。
func (f *Feature) View(c ui.C) {
	if f.app == nil {
		f.app = ui.Application(c)
	}
	if !f.loaded {
		f.reload()
	}
	i18n := f.deps.I18n
	f.errorBar(c)

	tabs := []int{tabGit, tabKeys, tabSSH, tabBackups}
	ui.Tabs(c, &f.tab, tabs, func(v int) string {
		switch v {
		case tabKeys:
			return i18n.T("git.tab.keys")
		case tabSSH:
			return i18n.T("git.tab.ssh")
		case tabBackups:
			return i18n.T("git.tab.backups")
		}
		return i18n.T("git.tab.git")
	}).Line()

	switch f.tab {
	case tabKeys:
		f.keysView(c)
	case tabSSH:
		f.sshView(c)
	case tabBackups:
		f.backupsView(c)
	default:
		f.gitView(c)
	}

	f.gitSaveDialog(c)
	f.generateDialog(c)
	f.quickGenerateDialog(c)
	f.batchConfigDialog(c)
	f.aliasDialog(c)
	f.deleteKeyDialog(c)
	f.privateKeyDialog(c)
	f.sshDeleteDialog(c)
	f.sshOutputDialog(c)
	f.restoreDialog(c)
	ui.Toasts(c, &f.toaster)

	if f.needReload {
		f.needReload = false
		f.reload()
	}
}

func (f *Feature) runner() Runner {
	if f.deps.Runner != nil {
		return f.deps.Runner
	}
	return systemRunner{}
}

func (f *Feature) homeDir() string {
	if f.deps.HomeDir != "" {
		return f.deps.HomeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

func (f *Feature) sshDir() string {
	return filepath.Join(f.homeDir(), ".ssh")
}

func (f *Feature) sshConfigPath() string {
	return filepath.Join(f.sshDir(), "config")
}

func (f *Feature) backupsStore() *backup.Store { return f.deps.Backups }

func (f *Feature) invalidate() {
	if f.deps.Invalidate != nil {
		f.deps.Invalidate()
	}
}

func (f *Feature) post(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	f.app.Post(fn)
}

// async 把命令类工作放到后台；测试（无窗口）时同步执行。
func (f *Feature) async(fn func()) {
	if f.app == nil {
		fn()
		return
	}
	go fn()
}

func (f *Feature) fail(err error) {
	if err == nil {
		return
	}
	f.err = kit.Humanize(err)
	f.invalidate()
}

func (f *Feature) failMsg(msg string) {
	f.err = msg
	f.invalidate()
}

func (f *Feature) errorBar(c ui.C) {
	if f.err == "" {
		return
	}
	f.notice.Reopen()
	f.notice.View(c, alert.Spec{
		Status:      ui.StatusDanger,
		Description: f.err,
		Action:      f.deps.I18n.T("common.copyDetails"),
		Closable:    true,
	}).FillWidth().PadX(kit.PagePad).PadTop(kit.PagePad)
	if f.notice.ActionClicked() {
		_ = clip.SetClipboardText(f.err)
	}
	if f.notice.Closed() {
		f.err = ""
	}
}

// ---------------------------------------------------------------------------
// 加载
// ---------------------------------------------------------------------------

type loadState struct {
	git     gitState
	keys    []sshKey
	agent   agentState
	ssh     *sshConfig
	backups []backup.Entry
	errs    []string
}

func (f *Feature) reload() {
	if !f.busy.CompareAndSwap(false, true) {
		return
	}
	if f.app == nil {
		f.applyLoaded(f.collect())
		return
	}
	go func() {
		st := f.collect()
		f.post(func() { f.applyLoaded(st) })
	}()
}

func (f *Feature) collect() loadState {
	ctx := context.Background()
	runner := f.runner()
	st := loadState{}
	st.git = loadGit(ctx, runner, f.homeDir())
	// git 读取失败与 ssh-agent 未启动都是常见状态，放在页头提示即可；
	// 只有真正的读写错误才进顶部错误条，避免每次打开页面都弹一条。
	st.keys, st.agent = loadSSHKeys(ctx, runner, f.sshDir())
	cfg, err := loadSSHConfig(f.sshConfigPath())
	if err != nil {
		st.errs = append(st.errs, kit.Humanize(err))
	}
	st.ssh = cfg
	if store := f.backupsStore(); store != nil {
		list, err := store.List("")
		if err != nil {
			st.errs = append(st.errs, kit.Humanize(err))
		}
		st.backups = list
	}
	return st
}

func (f *Feature) applyLoaded(st loadState) {
	f.busy.Store(false)
	f.loaded = true
	f.git = st.git
	f.gitForm = formFromValues(st.git.Values)
	f.keys = st.keys
	f.agent = st.agent
	f.ssh = st.ssh
	f.backups = st.backups
	f.err = strings.Join(st.errs, " · ")

	if f.ssh != nil {
		if f.sshSelected >= len(f.ssh.Blocks) {
			f.sshSelected = 0
			f.sshNew = false
		}
		if len(f.ssh.Blocks) == 0 {
			f.sshSelected = -1
		}
		if !f.sshNew && f.sshSelected >= 0 && f.sshSelected < len(f.ssh.Blocks) {
			f.sshDraft = f.ssh.Blocks[f.sshSelected].Draft()
			f.sshList.Select(f.sshSelected)
		}
		if f.sshRawMode {
			f.sshRawText = f.ssh.Render()
		}
	}
	f.invalidate()
}

// loadNow 供无头截图同步加载。
func (f *Feature) loadNow() { f.applyLoaded(f.collect()) }

// ---------------------------------------------------------------------------
// Git
// ---------------------------------------------------------------------------

func (f *Feature) gitView(c ui.C) {
	i18n := f.deps.I18n
	available := f.git.Available

	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		hint := i18n.T("git.ready")
		if !available {
			hint = i18n.T("git.noGit")
		}
		ui.Text(c, f.git.ConfigPath).FontSize(11).Muted().Ellipsis().Grow(1)
		ui.Text(c, hint).FontSize(11).Muted()
		if ui.Button(c, i18n.T("git.refresh")).Outline().Clicked() {
			f.reload()
		}
		save := ui.Button(c, i18n.T("git.save")).Outline()
		if !available {
			save = save.Disabled(true)
		}
		if save.Clicked() && available {
			f.askSaveGit()
		}
	})

	ui.Scroll(c).FillWidth().FillHeight().Scrollbars().Children(func() {
		ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(14).Children(func() {
			f.gitSection(c, i18n.T("git.section.identity"))
			f.gitTextField(c, "user.name", &f.gitForm.UserName)
			f.gitTextField(c, "user.email", &f.gitForm.UserEmail)

			f.gitSection(c, i18n.T("git.section.behavior"))
			f.gitChoice(c, "core.autocrlf", &f.gitForm.AutoCRLF, []string{"", "true", "input", "false"})
			f.gitTextField(c, "init.defaultBranch", &f.gitForm.DefaultBranch)
			f.gitTextField(c, "core.editor", &f.gitForm.Editor)
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Checkbox(c, &f.gitForm.QuotePath, "core.quotepath")
			})

			f.gitSection(c, i18n.T("git.section.network"))
			f.gitTextField(c, "credential.helper", &f.gitForm.CredentialHelper)
			f.gitTextField(c, "http.proxy", &f.gitForm.HTTPProxy)
			f.gitTextField(c, "https.proxy", &f.gitForm.HTTPSProxy)

			f.gitSection(c, i18n.T("git.section.other"))
			f.gitChoice(c, "pull.rebase", &f.gitForm.PullRebase, []string{"", "false", "true", "merges", "interactive"})
			f.gitChoice(c, "push.default", &f.gitForm.PushDefault, []string{"", "simple", "current", "upstream", "matching", "nothing"})
			f.gitTextField(c, "core.sshCommand", &f.gitForm.SSHCommand)

			if len(f.git.Includes) > 0 {
				f.gitSection(c, i18n.T("git.section.includes"))
				for _, rule := range f.git.Includes {
					ui.Text(c, rule.Condition+" → "+rule.Path).FontSize(11).Muted().Ellipsis()
				}
			}
		})
	})
}

func (f *Feature) gitSection(c ui.C, title string) {
	ui.Text(c, title).FontSize(13).Bold().PadTop(4)
}

func (f *Feature) gitTextField(c ui.C, label string, value *string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.TextField(c, value, "", "").FillWidth()
	})
}

func (f *Feature) gitChoice(c ui.C, label string, value *string, options []string) {
	i18n := f.deps.I18n
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.Choice(c, value, options, func(v string) string {
			if v == "" {
				return i18n.T("git.default")
			}
			return v
		}).FillWidth()
	})
}

func (f *Feature) askSaveGit() {
	changes := diffForm(f.git.Values, f.gitForm)
	if len(changes) == 0 {
		f.toaster.Show(f.deps.I18n.T("git.noChanges"), "", ui.ToastInfo)
		return
	}
	f.gitPending = changes
	f.gitSaveOpen = true
}

func (f *Feature) gitSaveDialog(c ui.C) {
	if !f.gitSaveOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.gitSaveOpen, i18n.T("git.saveTitle"), ui.ModalSpec{Width: 720, Height: 420},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					for _, change := range f.gitPending {
						f.diffLine(c, change.Key, change.Old, change.New)
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.gitSaveOpen = false
			}
			if ui.Button(c, i18n.T("git.save")).Outline().Clicked() {
				f.applyGit()
			}
		})
}

func (f *Feature) applyGit() {
	changes := append([]keyChange(nil), f.gitPending...)
	runner := f.runner()
	gitPath := f.git.GitPath
	configPath := f.git.ConfigPath
	backups := f.backupsStore()

	f.async(func() {
		var entry *backup.Entry
		if _, err := os.Stat(configPath); err == nil {
			if backups == nil {
				f.post(func() { f.gitSaveOpen = false; f.failMsg(f.deps.I18n.T("git.noBackup")) })
				return
			}
			saved, err := backups.Save("git", "gitconfig", configPath)
			if err != nil {
				f.post(func() { f.gitSaveOpen = false; f.fail(err) })
				return
			}
			entry = &saved
		}
		if err := applyGitChanges(context.Background(), runner, gitPath, changes); err != nil {
			if entry != nil && backups != nil {
				_ = backups.Restore(*entry)
			}
			f.post(func() { f.gitSaveOpen = false; f.fail(err); f.needReload = true })
			return
		}
		f.post(func() {
			f.gitSaveOpen = false
			f.toaster.Show(f.deps.I18n.T("git.saved"), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// ---------------------------------------------------------------------------
// SSH 密钥
// ---------------------------------------------------------------------------

func (f *Feature) keysView(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, f.sshDir()).FontSize(11).Muted().Ellipsis().Grow(1)
		agentText := i18n.T("git.key.agentOn")
		if !f.agent.Available {
			agentText = i18n.T("git.key.agentOff")
		}
		ui.Text(c, agentText).FontSize(11).Muted()
		if ui.Button(c, i18n.T("git.refresh")).Outline().Clicked() {
			f.reload()
		}
		if ui.Button(c, i18n.T("git.key.generate")).Outline().Clicked() {
			f.genOpen = true
			f.genName = ""
			f.genComment = ""
			f.genPass = ""
			f.genErr = ""
			f.genType = "ed25519"
			f.genBits = 4096
		}
		if ui.Button(c, i18n.T("git.key.quick")).Outline().Clicked() {
			f.quickOpen = true
			f.quickErr = ""
		}
	})

	if len(f.keys) == 0 {
		empty.View(c, empty.Spec{
			Icon:        kit.IconEmptyInbox,
			Boxed:       true,
			Title:       i18n.T("git.key.empty"),
			Description: i18n.T("git.key.emptyHint"),
		}, nil).Grow(1).FillWidth()
		return
	}

	ui.List(c, &f.keyList, len(f.keys), func(row ui.ListRow) {
		f.keyRow(row)
	}).Grow(1).FillWidth()
}

func (f *Feature) keyRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.keys) {
		return
	}
	key := f.keys[row.Index]
	i18n := f.deps.I18n

	row.Element.PadX(10).PadY(9).Gap(10).Items(ui.Center)
	row.Element.Children(func() {
		ui.Column(row.C).Grow(1).Gap(3).Children(func() {
			ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(row.C, key.Name).FontSize(13).Bold()
				if key.Type != "" {
					label := strings.ToUpper(key.Type)
					if key.Bits > 0 {
						label = fmt.Sprintf("%s · %d", label, key.Bits)
					}
					ui.Badge(row.C, label)
				}
				if key.Comment != "" {
					tag := key.Comment
					if r := []rune(tag); len(r) > 24 {
						tag = string(r[:24]) + "…"
					}
					ui.Badge(row.C, tag).Secondary().Hit(ui.ID(row.C), tag).Tooltip(key.Comment)
				}
				if key.Encrypted {
					ui.Badge(row.C, i18n.T("git.key.encrypted"))
				}
				if key.InAgent {
					ui.Badge(row.C, i18n.T("git.key.inAgent"))
				}
			})
			fp := key.Fingerprint
			if fp == "" {
				fp = i18n.T("git.key.noFingerprint")
			}
			ui.Text(row.C, fp).FontSize(10).Muted().Ellipsis()
			ui.Text(row.C, key.PrivatePath).FontSize(10).Muted().Ellipsis()
		})

		if ui.Button(row.C, i18n.T("git.key.viewPrivate")).Icon(kit.IconActionPreview).Ghost().Small().IconOnly().
			Tooltip(i18n.T("git.key.viewPrivate")).Clicked() {
			f.viewPrivateKey(key)
		}
		if ui.Button(row.C, i18n.T("git.key.copy")).Icon(kit.IconActionCopy).Ghost().Small().IconOnly().
			Tooltip(i18n.T("git.key.copy")).Disabled(!key.HasPublic).Clicked() {
			f.copyPublicKey(key)
		}
		add := ui.Button(row.C, i18n.T("git.key.addAgent")).Ghost().Small()
		if key.InAgent {
			add = add.Disabled(true)
		}
		if add.Clicked() {
			f.agentAction(key, false)
		}
		remove := ui.Button(row.C, i18n.T("git.key.removeAgent")).Ghost().Small()
		if !key.InAgent {
			remove = remove.Disabled(true)
		}
		if remove.Clicked() {
			f.agentAction(key, true)
		}
		if ui.Button(row.C, i18n.T("git.key.delete")).Icon(kit.IconActionDelete).Ghost().Small().IconOnly().
			Tooltip(i18n.T("git.key.delete")).Destructive().Clicked() {
			f.delTarget = key
			f.delTyped = ""
			f.delErr = ""
			f.delOpen = true
		}
	})
}

func (f *Feature) copyPublicKey(key sshKey) {
	raw, err := os.ReadFile(key.PublicPath)
	if err != nil {
		f.fail(err)
		return
	}
	if err := clip.SetClipboardText(strings.TrimSpace(string(raw))); err != nil {
		f.fail(err)
		return
	}
	f.toaster.Show(f.deps.I18n.T("git.key.copied"), "", ui.ToastSuccess)
}

// viewPrivateKey 打开私钥查看弹窗；只读展示，不落盘、不复制。
func (f *Feature) viewPrivateKey(key sshKey) {
	f.privTarget = key
	f.privText = ""
	f.privErr = ""
	if raw, err := os.ReadFile(key.PrivatePath); err != nil {
		f.privErr = kit.Humanize(err)
	} else {
		f.privText = string(raw)
	}
	f.privOpen = true
}

func (f *Feature) privateKeyDialog(c ui.C) {
	if !f.privOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.privOpen, i18n.Tf("git.key.privateTitle", "name", f.privTarget.Name), ui.ModalSpec{Width: 760, Height: 460},
		func() {
			ui.Column(c).FillWidth().Grow(1).Gap(8).Children(func() {
				ui.Text(c, i18n.T("git.key.privateHint")).FontSize(11).Muted()
				if f.privErr != "" {
					ui.Text(c, f.privErr).FontSize(11).Muted()
					return
				}
				ui.TextArea(c, &f.privText, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
			})
		},
		func() {
			if ui.Button(c, i18n.T("git.close")).Outline().Clicked() {
				f.privOpen = false
			}
		})
}

// agentAction 把密钥加入或移出 ssh-agent。
func (f *Feature) agentAction(key sshKey, remove bool) {
	runner := f.runner()
	f.async(func() {
		sshAdd, err := runner.Look("ssh-add")
		if err != nil {
			f.post(func() { f.failMsg(f.deps.I18n.T("git.key.agentMissing")) })
			return
		}
		err = sshAddKey(context.Background(), runner, sshAdd, key.PrivatePath, remove)
		f.post(func() {
			if err != nil {
				f.fail(err)
				return
			}
			msg := f.deps.I18n.T("git.key.agentAdded")
			if remove {
				msg = f.deps.I18n.T("git.key.agentRemoved")
			}
			f.toaster.Show(msg, "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

func (f *Feature) generateDialog(c ui.C) {
	if !f.genOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.genOpen, i18n.T("git.key.generateTitle"), ui.ModalSpec{Width: 620, Height: 460},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					f.gitTextField(c, i18n.T("git.key.name"), &f.genName)
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, i18n.T("git.key.type")).FontSize(11).Muted()
						if ui.Choice(c, &f.genType, []string{"ed25519", "rsa", "ecdsa"}, nil).Changed() {
							if f.genType == "ed25519" {
								f.genBits = 0
							} else if f.genType == "rsa" {
								f.genBits = 4096
							} else {
								f.genBits = 521
							}
						}
					})
					if f.genType == "rsa" || f.genType == "ecdsa" {
						bits := fmt.Sprintf("%d", f.genBits)
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							ui.Text(c, i18n.T("git.key.bits")).FontSize(11).Muted()
							options := []string{"2048", "3072", "4096"}
							if f.genType == "ecdsa" {
								options = []string{"256", "384", "521"}
							}
							if ui.Choice(c, &bits, options, nil).Changed() {
								fmt.Sscanf(bits, "%d", &f.genBits)
							}
						})
					}
					f.gitTextField(c, i18n.T("git.key.comment"), &f.genComment)
					f.gitTextField(c, i18n.T("git.key.passphrase"), &f.genPass)
					ui.Text(c, i18n.T("git.key.passphraseHint")).FontSize(10).Muted()
					if f.genErr != "" {
						ui.Text(c, f.genErr).FontSize(11).Muted()
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.genOpen = false
			}
			if ui.Button(c, i18n.T("git.key.generate")).Outline().Clicked() {
				f.applyGenerate()
			}
		})
}

func (f *Feature) applyGenerate() {
	name := strings.TrimSpace(f.genName)
	if err := validateKeyName(name); err != nil {
		f.genErr = err.Error()
		return
	}
	runner := f.runner()
	genType := f.genType
	bits := f.genBits
	comment := f.genComment
	pass := f.genPass
	dir := f.sshDir()

	f.async(func() {
		keygen, err := runner.Look("ssh-keygen")
		if err != nil {
			f.post(func() { f.genErr = f.deps.I18n.T("git.key.noKeygen") })
			return
		}
		err = generateSSHKey(context.Background(), runner, keygen, dir, name, genType, bits, comment, pass)
		f.post(func() {
			if err != nil {
				f.genErr = kit.Humanize(err)
				return
			}
			f.genOpen = false
			f.toaster.Show(f.deps.I18n.T("git.key.generated"), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// quickGenerateDialog 是「快速生成」：按平台模板一键生成密钥。
func (f *Feature) quickGenerateDialog(c ui.C) {
	if !f.quickOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.quickOpen, i18n.T("git.key.quickTitle"), ui.ModalSpec{Width: 660, Height: 560},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, i18n.T("git.key.quickHint")).FontSize(11).Muted()
					for idx, tpl := range quickKeyTemplates() {
						cc := c.KeyInt(idx)
						ui.Row(cc).FillWidth().PadY(8).Gap(10).Items(ui.Center).Children(func() {
							ui.Column(cc).Grow(1).Gap(2).Children(func() {
								ui.Text(cc, i18n.T(tpl.TitleKey)).FontSize(13).Bold()
								ui.Text(cc, fmt.Sprintf("%s · %s", strings.ToUpper(tpl.Type), tpl.Name)).FontSize(10).Muted()
							})
							if ui.Button(c.KeyInt(1000+idx), i18n.T("git.key.generate")).Outline().Small().Clicked() {
								f.applyQuickGenerate(tpl)
							}
						})
					}
					if f.quickErr != "" {
						ui.Text(c, f.quickErr).FontSize(11).Muted()
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("git.close")).Outline().Clicked() {
				f.quickOpen = false
			}
		})
}

func (f *Feature) applyQuickGenerate(tpl keyTemplate) {
	for _, key := range f.keys {
		if key.Name == tpl.Name {
			f.quickErr = f.deps.I18n.T("git.key.quickExists")
			return
		}
	}
	runner := f.runner()
	dir := f.sshDir()
	f.async(func() {
		keygen, err := runner.Look("ssh-keygen")
		if err != nil {
			f.post(func() { f.quickErr = f.deps.I18n.T("git.key.noKeygen") })
			return
		}
		err = generateSSHKey(context.Background(), runner, keygen, dir, tpl.Name, tpl.Type, tpl.Bits, tpl.Comment, "")
		f.post(func() {
			if err != nil {
				f.quickErr = kit.Humanize(err)
				return
			}
			f.quickOpen = false
			f.toaster.Show(f.deps.I18n.Tf("git.key.quickDone", "name", tpl.Name), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// batchConfigDialog 是「一键配置」：选平台后生成密钥并写入 Host。
func (f *Feature) batchConfigDialog(c ui.C) {
	if !f.batchOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.batchOpen, i18n.T("git.ssh.quickConfigTitle"), ui.ModalSpec{Width: 720, Height: 520},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, i18n.T("git.ssh.quickConfigHint")).FontSize(11).Muted()
					for idx, tpl := range quickHostTemplates() {
						keyTpl, _ := keyTemplateByID(tpl.KeyID)
						cc := c.KeyInt(idx)
						ui.Row(cc).FillWidth().PadY(8).Gap(10).Items(ui.Center).Children(func() {
							ui.Column(cc).Grow(1).Gap(2).Children(func() {
								ui.Text(cc, i18n.T(tpl.TitleKey)).FontSize(13).Bold()
								ui.Text(cc, fmt.Sprintf("Host %s · %s · ~/.ssh/%s", tpl.Host, tpl.HostName, keyTpl.Name)).FontSize(10).Muted()
							})
							if ui.Button(c.KeyInt(1000+idx), i18n.T("git.ssh.quickConfig")).Outline().Small().Clicked() {
								f.applyBatchConfig(tpl)
							}
						})
					}
					if f.batchErr != "" {
						ui.Text(c, f.batchErr).FontSize(11).Muted()
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("git.close")).Outline().Clicked() {
				f.batchOpen = false
			}
		})
}

func (f *Feature) applyBatchConfig(tpl hostTemplate) {
	if f.hasHost(tpl.Host) {
		f.batchErr = f.deps.I18n.Tf("git.ssh.batchExists", "host", tpl.Host)
		return
	}
	keyTpl, ok := keyTemplateByID(tpl.KeyID)
	if !ok {
		return
	}
	next := f.copySSH()
	if next == nil {
		return
	}
	draft := sshDraft{
		Host: tpl.Host, HostName: tpl.HostName, User: tpl.User, Port: tpl.Port,
		IdentityFile: "~/.ssh/" + keyTpl.Name, IdentitiesOnly: true,
		PreferredAuth: "publickey", Comment: keyTpl.Comment,
	}
	next.Blocks = append(next.Blocks, parseSSHBlock(newBlockLines(draft)))

	haveKey := false
	for _, key := range f.keys {
		if key.Name == keyTpl.Name {
			haveKey = true
			break
		}
	}
	runner := f.runner()
	dir := f.sshDir()

	f.async(func() {
		if !haveKey {
			keygen, err := runner.Look("ssh-keygen")
			if err != nil {
				f.post(func() { f.batchErr = f.deps.I18n.T("git.key.noKeygen") })
				return
			}
			if err := generateSSHKey(context.Background(), runner, keygen, dir, keyTpl.Name, keyTpl.Type, keyTpl.Bits, keyTpl.Comment, ""); err != nil {
				f.post(func() { f.batchErr = kit.Humanize(err) })
				return
			}
		}
		if err := f.commitSSHSync(next, tpl.Host); err != nil {
			f.post(func() {
				f.batchErr = kit.Humanize(err)
				f.needReload = true
			})
			return
		}
		f.post(func() {
			f.batchOpen = false
			f.toaster.Show(f.deps.I18n.Tf("git.ssh.quickConfigDone", "host", tpl.Host), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// hasHost 判断配置里是否已有某个 Host 别名。
func (f *Feature) hasHost(host string) bool {
	if f.ssh == nil {
		return false
	}
	for _, block := range f.ssh.Blocks {
		if firstToken(block.Host) == host {
			return true
		}
	}
	return false
}

// aliasDialog 是「别名替换」：把 Git 地址里的主机名换成当前 Host 别名。
func (f *Feature) aliasDialog(c ui.C) {
	if !f.aliasOpen {
		return
	}
	i18n := f.deps.I18n
	alias := firstToken(f.sshDraft.Host)
	f.aliasURL, f.aliasFull = ReplaceHostInText(f.aliasInput, alias)
	f.aliasCommand = GitRemoteCommand(f.aliasURL)

	ui.Modal(c, &f.aliasOpen, i18n.Tf("git.ssh.aliasTitle", "host", alias), ui.ModalSpec{Width: 780, Height: 560},
		func() {
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					ui.Text(c, i18n.T("git.ssh.aliasHint")).FontSize(11).Muted()
					ui.TextArea(c, &f.aliasInput, "", i18n.T("git.ssh.aliasPlaceholder")).FillWidth().Height(84)

					if f.aliasURL == "" {
						ui.Text(c, i18n.T("git.ssh.aliasEmpty")).FontSize(11).Muted()
						return
					}
					f.aliasOutput(c, i18n.T("git.ssh.aliasUrl"), f.aliasURL)
					if f.aliasFull != "" && f.aliasFull != f.aliasURL {
						f.aliasOutput(c, i18n.T("git.ssh.aliasFull"), f.aliasFull)
					}
					if f.aliasCommand != "" {
						f.aliasOutput(c, i18n.T("git.ssh.aliasCommand"), f.aliasCommand)
					}
				})
			})
		},
		func() {
			if ui.Button(c, i18n.T("git.close")).Ghost().Clicked() {
				f.aliasOpen = false
			}
			if f.aliasURL != "" {
				if ui.Button(c, i18n.T("git.copyResult")).Outline().Clicked() {
					text := f.aliasFull
					if text == "" {
						text = f.aliasURL
					}
					f.copyText(text)
				}
			}
		})
}

// aliasOutput 是「标签 + 只读文本 + 复制按钮」。
func (f *Feature) aliasOutput(c ui.C, label, value string) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(11).Muted()
			ui.Spacer(c)
			if ui.Button(c, f.deps.I18n.T("git.key.copy")).Icon(kit.IconActionCopy).Ghost().Small().IconOnly().
				Tooltip(f.deps.I18n.T("git.key.copy")).Clicked() {
				f.copyText(value)
			}
		})
		ui.Text(c, value).FontSize(11).Ellipsis()
	})
}

func (f *Feature) copyText(text string) {
	if err := clip.SetClipboardText(text); err != nil {
		f.fail(err)
		return
	}
	f.toaster.Show(f.deps.I18n.T("git.copied"), "", ui.ToastSuccess)
}

func (f *Feature) deleteKeyDialog(c ui.C) {
	if !f.delOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.delOpen, i18n.T("git.key.deleteTitle"), ui.ModalSpec{Width: 560},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("git.key.deleteBody", "name", f.delTarget.Name)).FontSize(12)
				ui.Text(c, i18n.T("git.key.deleteHint")).FontSize(11).Muted()
				ui.TextField(c, &f.delTyped, "", f.delTarget.Name).FillWidth()
				if f.delErr != "" {
					ui.Text(c, f.delErr).FontSize(11).Muted()
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.delOpen = false
			}
			del := ui.Button(c, i18n.T("git.key.delete")).Destructive()
			if strings.TrimSpace(f.delTyped) != f.delTarget.Name {
				del = del.Disabled(true)
			}
			if del.Clicked() {
				f.applyDeleteKey()
			}
		})
}

func (f *Feature) applyDeleteKey() {
	key := f.delTarget
	backups := f.backupsStore()
	paths := make([]string, 0, 2)
	for _, path := range []string{key.PrivatePath, key.PublicPath} {
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		f.delOpen = false
		f.needReload = true
		return
	}
	if backups == nil {
		f.delErr = f.deps.I18n.T("git.noBackup")
		return
	}

	f.async(func() {
		if _, err := backups.Save("ssh", "delete key "+key.Name, paths...); err != nil {
			f.post(func() { f.delErr = kit.Humanize(err) })
			return
		}
		for _, path := range paths {
			_ = os.Remove(path)
		}
		f.post(func() {
			f.delOpen = false
			f.toaster.Show(f.deps.I18n.T("git.key.deleted"), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// ---------------------------------------------------------------------------
// SSH config
// ---------------------------------------------------------------------------

func (f *Feature) sshView(c ui.C) {
	i18n := f.deps.I18n
	if f.ssh == nil {
		return
	}
	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(6).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, f.ssh.Path).FontSize(11).Muted().Ellipsis().Grow(1)
		if f.ssh.HasInclude() {
			ui.Text(c, i18n.T("git.ssh.includeHint")).FontSize(10).Muted()
		}
		if ui.Button(c, i18n.T("git.refresh")).Outline().Small().Clicked() {
			f.reload()
		}
		rawLabel := i18n.T("git.ssh.raw")
		if f.sshRawMode {
			rawLabel = i18n.T("git.ssh.form")
		}
		if ui.Button(c, rawLabel).Outline().Small().Clicked() {
			f.sshRawMode = !f.sshRawMode
			if f.sshRawMode {
				f.sshRawText = f.ssh.Render()
			} else if f.sshSelected >= 0 && f.sshSelected < len(f.ssh.Blocks) {
				f.sshDraft = f.ssh.Blocks[f.sshSelected].Draft()
			}
		}
	})

	if f.sshRawMode {
		f.sshRawEditor(c)
		return
	}

	ui.Row(c).FillWidth().Grow(1).Children(func() {
		ui.Column(c).Width(280).FillHeight().PadX(kit.PagePad).Gap(8).Children(func() {
			ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("git.ssh.count", "n", fmt.Sprintf("%d", len(f.ssh.Blocks)))).FontSize(11).Muted()
				ui.Spacer(c)
				if ui.Button(c, i18n.T("git.ssh.quickConfig")).Outline().Small().Clicked() {
					f.batchOpen = true
					f.batchErr = ""
				}
				if ui.Button(c, i18n.T("git.ssh.new")).Outline().Small().Clicked() {
					f.sshNew = true
					f.sshSelected = -1
					f.sshDraft = sshDraft{User: "git", PreferredAuth: "publickey", IdentitiesOnly: true, New: true}
				}
			})
			if len(f.ssh.Blocks) == 0 {
				ui.Text(c, i18n.T("git.ssh.empty")).FontSize(11).Muted()
				return
			}
			ui.List(c, &f.sshList, len(f.ssh.Blocks), func(row ui.ListRow) {
				if row.Index < 0 || row.Index >= len(f.ssh.Blocks) {
					return
				}
				block := f.ssh.Blocks[row.Index]
				row.Element.PadX(8).PadY(8).Gap(4)
				if row.Selected() && !f.sshNew {
					row.Element.Background(row.C.Theme().Secondary)
				}
				row.Element.Children(func() {
					ui.Column(row.C).Grow(1).Gap(2).Children(func() {
						ui.Text(row.C, block.Host).FontSize(13).Bold().Ellipsis()
						ui.Text(row.C, block.HostName).FontSize(10).Muted().Ellipsis()
					})
				})
			}).Grow(1).FillWidth()
			if f.sshList.Changed() {
				if idx := f.sshList.Selected(); idx >= 0 && idx < len(f.ssh.Blocks) {
					f.sshNew = false
					f.sshSelected = idx
					f.sshDraft = f.ssh.Blocks[idx].Draft()
				}
			}
		})
		ui.Divider(c)
		ui.Column(c).Grow(1).FillHeight().Children(func() {
			f.sshForm(c)
		})
	})
}

func (f *Feature) sshForm(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).FillWidth().FillHeight().Children(func() {
		ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().Pad(kit.PagePad).Gap(10).Children(func() {
				if f.sshNew {
					ui.Text(c, i18n.T("git.ssh.newHint")).FontSize(11).Muted()
				}
				f.gitTextField(c, "Host", &f.sshDraft.Host)
				f.gitTextField(c, "HostName", &f.sshDraft.HostName)
				f.gitTextField(c, "User", &f.sshDraft.User)
				f.gitTextField(c, "Port", &f.sshDraft.Port)
				f.gitTextField(c, "IdentityFile", &f.sshDraft.IdentityFile)
				ui.Row(c).Items(ui.Center).Children(func() {
					ui.Checkbox(c, &f.sshDraft.IdentitiesOnly, "IdentitiesOnly")
				})
				f.gitTextField(c, "PreferredAuthentications", &f.sshDraft.PreferredAuth)
				f.gitTextField(c, "ServerAliveInterval", &f.sshDraft.AliveInterval)
				f.gitTextField(c, i18n.T("git.ssh.comment"), &f.sshDraft.Comment)
			})
		})
		// 动作条固定在底部：表单再长也不会被滚出窗口。
		ui.Divider(c)
		ui.Row(c).FillWidth().PadX(kit.PagePad).PadY(8).Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(c, i18n.T("git.ssh.validate")).Outline().Small().Clicked() {
				f.validateSSH(false)
			}
			if ui.Button(c, i18n.T("git.ssh.test")).Outline().Small().Clicked() {
				f.validateSSH(true)
			}
			ui.Spacer(c)
			if !f.sshNew && f.sshSelected >= 0 {
				if ui.Button(c, i18n.T("git.ssh.alias")).Outline().Small().Clicked() {
					f.aliasOpen = true
					f.aliasInput = ""
				}
				if ui.Button(c, i18n.T("git.ssh.delete")).Destructive().Small().Clicked() {
					f.sshDeleteOpen = true
				}
			}
			if ui.Button(c, i18n.T("git.save")).Outline().Small().Clicked() {
				f.saveSSH()
			}
		})
	})
}

func (f *Feature) sshRawEditor(c ui.C) {
	i18n := f.deps.I18n
	ui.Column(c).FillWidth().FillHeight().Pad(kit.PagePad).Gap(8).Children(func() {
		ui.Text(c, i18n.T("git.ssh.rawHint")).FontSize(11).Muted()
		ui.TextArea(c, &f.sshRawText, "", "").FillWidth().Grow(1).Mono()
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.sshRawMode = false
			}
			if ui.Button(c, i18n.T("git.save")).Outline().Clicked() {
				f.saveSSHRaw()
			}
		})
	})
}

// copySSH 深拷贝当前配置，供编辑/批量配置在后台修改。
func (f *Feature) copySSH() *sshConfig {
	if f.ssh == nil {
		return nil
	}
	next := &sshConfig{
		Path:       f.ssh.Path,
		EOL:        f.ssh.EOL,
		TrailingNL: true,
		Preamble:   append([]string(nil), f.ssh.Preamble...),
	}
	next.Blocks = make([]sshBlock, len(f.ssh.Blocks))
	for i, block := range f.ssh.Blocks {
		next.Blocks[i] = parseSSHBlock(append([]string(nil), block.Raw...))
	}
	return next
}

// nextSSH 构造一份应用草稿后的配置副本。
func (f *Feature) nextSSH() *sshConfig {
	next := f.copySSH()
	if next == nil {
		return nil
	}
	if f.sshNew {
		next.Blocks = append(next.Blocks, parseSSHBlock(newBlockLines(f.sshDraft)))
		return next
	}
	if f.sshSelected >= 0 && f.sshSelected < len(next.Blocks) {
		raw := ApplyDraft(next.Blocks[f.sshSelected].Raw, f.sshDraft)
		next.Blocks[f.sshSelected] = parseSSHBlock(raw)
	}
	return next
}

func (f *Feature) saveSSH() {
	if f.ssh == nil {
		return
	}
	if strings.TrimSpace(f.sshDraft.Host) == "" {
		f.failMsg(f.deps.I18n.T("git.ssh.hostRequired"))
		return
	}
	if err := validatePort(f.sshDraft.Port); err != nil {
		f.fail(err)
		return
	}
	// 没有选中块（配置为空或列表未选中）时按新建处理，避免索引越界。
	if !f.sshNew && (f.sshSelected < 0 || f.sshSelected >= len(f.ssh.Blocks)) {
		f.sshNew = true
	}
	next := f.nextSSH()
	if next == nil {
		return
	}
	selectIndex := f.sshSelected
	if f.sshNew {
		selectIndex = len(next.Blocks) - 1
	}
	f.commitSSH(next, next.Blocks[selectIndex].Host, selectIndex, false)
}

func (f *Feature) saveSSHRaw() {
	next := parseSSHConfigText(f.sshConfigPath(), f.sshRawText)
	alias := firstHost(next)
	f.commitSSH(next, alias, 0, true)
}

func (f *Feature) commitSSH(next *sshConfig, alias string, selectIndex int, raw bool) {
	f.async(func() {
		if err := f.commitSSHSync(next, alias); err != nil {
			f.post(func() {
				f.fail(err)
				f.needReload = true
			})
			return
		}
		f.post(func() {
			f.sshNew = false
			f.sshRawMode = raw && f.sshRawMode
			f.sshSelected = selectIndex
			f.toaster.Show(f.deps.I18n.T("git.ssh.saved"), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// commitSSHSync 备份 → 原子写 → ssh -G 校验；失败时恢复旧文件。
func (f *Feature) commitSSHSync(next *sshConfig, alias string) error {
	runner := f.runner()
	backups := f.backupsStore()
	path := next.Path

	var entry *backup.Entry
	existed := false
	if _, err := os.Stat(path); err == nil {
		existed = true
		if backups == nil {
			return fmt.Errorf("%s", f.deps.I18n.T("git.noBackup"))
		}
		saved, err := backups.Save("sshconfig", "edit ssh config", path)
		if err != nil {
			return err
		}
		entry = &saved
	}
	if err := writeSSHConfig(next); err != nil {
		return err
	}
	if sshPath, err := runner.Look("ssh"); err == nil && alias != "" {
		output, ok := runSSHValidate(context.Background(), runner, sshPath, path, alias)
		if !ok {
			if entry != nil && backups != nil {
				_ = backups.Restore(*entry)
			} else if !existed {
				_ = os.Remove(path)
			}
			return fmt.Errorf("%s", f.deps.I18n.Tf("git.ssh.invalid", "out", output))
		}
	}
	return nil
}

func (f *Feature) validateSSH(connect bool) {
	sshPath, err := f.runner().Look("ssh")
	if err != nil {
		f.failMsg(f.deps.I18n.T("git.ssh.noSSH"))
		return
	}
	alias := firstToken(f.sshDraft.Host)
	if alias == "" {
		f.failMsg(f.deps.I18n.T("git.ssh.hostRequired"))
		return
	}
	path := f.sshConfigPath()
	if f.ssh != nil && f.ssh.Path != "" {
		path = f.ssh.Path
	}
	runner := f.runner()
	f.sshTesting = connect
	f.sshOutput = f.deps.I18n.T("git.ssh.running")
	f.sshOutputTitle = f.deps.I18n.T("git.ssh.validate")
	if connect {
		f.sshOutputTitle = f.deps.I18n.T("git.ssh.test")
	}
	f.sshOutputOpen = true

	f.async(func() {
		var output string
		var ok bool
		if connect {
			output, ok = runSSHTest(context.Background(), runner, sshPath, path, alias)
		} else {
			output, ok = runSSHValidate(context.Background(), runner, sshPath, path, alias)
		}
		status := f.deps.I18n.T("git.ssh.failed")
		if ok {
			status = f.deps.I18n.T("git.ssh.ok")
		}
		f.post(func() {
			f.sshTesting = false
			if strings.TrimSpace(output) == "" {
				output = status
			} else {
				output = status + "\n\n" + output
			}
			f.sshOutput = output
			f.invalidate()
		})
	})
}

func firstHost(cfg *sshConfig) string {
	if cfg == nil {
		return ""
	}
	for _, block := range cfg.Blocks {
		if host := firstToken(block.Host); host != "" {
			return host
		}
	}
	return ""
}

func firstToken(value string) string {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func (f *Feature) sshDeleteDialog(c ui.C) {
	if !f.sshDeleteOpen || f.ssh == nil || f.sshSelected < 0 || f.sshSelected >= len(f.ssh.Blocks) {
		f.sshDeleteOpen = false
		return
	}
	host := f.ssh.Blocks[f.sshSelected].Host
	open := true
	if ui.AlertDialog(c, &open, ui.AlertDialogSpec{
		Title:         f.deps.I18n.T("git.ssh.deleteTitle"),
		Description:   f.deps.I18n.Tf("git.ssh.deleteBody", "host", host),
		ActionLabel:   f.deps.I18n.T("git.ssh.delete"),
		CancelLabel:   f.deps.I18n.T("common.cancel"),
		ActionVariant: ui.ButtonDestructive,
	}) {
		next := f.nextSSH()
		if next != nil {
			next.Blocks = append(next.Blocks[:f.sshSelected], next.Blocks[f.sshSelected+1:]...)
			selectIndex := f.sshSelected
			if selectIndex >= len(next.Blocks) {
				selectIndex = len(next.Blocks) - 1
			}
			f.commitSSH(next, firstHost(next), selectIndex, false)
		}
	}
	f.sshDeleteOpen = open
}

func (f *Feature) sshOutputDialog(c ui.C) {
	if !f.sshOutputOpen {
		return
	}
	i18n := f.deps.I18n
	ui.Modal(c, &f.sshOutputOpen, f.sshOutputTitle, ui.ModalSpec{Width: 760, Height: 460},
		func() {
			if f.sshTesting {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Spinner(c)
					ui.Text(c, i18n.T("git.ssh.running")).FontSize(11).Muted()
				})
			}
			ui.TextArea(c, &f.sshOutput, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
		},
		func() {
			if ui.Button(c, i18n.T("git.close")).Outline().Clicked() {
				f.sshOutputOpen = false
			}
		})
}

// ---------------------------------------------------------------------------
// 备份
// ---------------------------------------------------------------------------

func (f *Feature) backupsView(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Pad(kit.PagePad).PadBottom(8).Gap(8).Items(ui.Center).Children(func() {
		dir := ""
		if f.backupsStore() != nil {
			dir = f.backupsStore().Dir()
		}
		ui.Text(c, dir).FontSize(11).Muted().Ellipsis().Grow(1)
		if ui.Button(c, i18n.T("git.refresh")).Outline().Clicked() {
			f.reload()
		}
	})
	if len(f.backups) == 0 {
		empty.View(c, empty.Spec{
			Icon:        kit.IconEmptyInbox,
			Boxed:       true,
			Title:       i18n.T("git.backup.empty"),
			Description: i18n.T("git.backup.emptyHint"),
		}, nil).Grow(1).FillWidth()
		return
	}
	ui.List(c, &f.backupList, len(f.backups), func(row ui.ListRow) {
		if row.Index < 0 || row.Index >= len(f.backups) {
			return
		}
		entry := f.backups[row.Index]
		row.Element.PadX(10).PadY(8).Gap(10).Items(ui.Center)
		row.Element.Children(func() {
			ui.Column(row.C).Grow(1).Gap(3).Children(func() {
				ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(row.C, entry.Time.Local().Format("2006-01-02 15:04:05")).FontSize(12)
					ui.Badge(row.C, entry.Kind).Width(76)
					ui.Text(row.C, entry.Note).FontSize(11).Muted()
				})
				names := make([]string, 0, len(entry.Files))
				for _, file := range entry.Files {
					names = append(names, filepath.Base(file.Source))
				}
				ui.Text(row.C, strings.Join(names, ", ")).FontSize(10).Muted().Ellipsis()
			})
			if ui.Button(row.C, i18n.T("git.backup.restore")).Outline().Small().Clicked() {
				f.restoreTarget = entry
				f.restoreOpen = true
			}
		})
	}).Grow(1).FillWidth()
}

func (f *Feature) restoreDialog(c ui.C) {
	if !f.restoreOpen {
		return
	}
	i18n := f.deps.I18n
	entry := f.restoreTarget
	ui.Modal(c, &f.restoreOpen, i18n.T("git.backup.restoreTitle"), ui.ModalSpec{Width: 620},
		func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, i18n.Tf("git.backup.restoreBody",
					"kind", entry.Kind,
					"time", entry.Time.Local().Format("2006-01-02 15:04:05"),
				)).FontSize(12)
				for _, file := range entry.Files {
					ui.Text(c, file.Source).FontSize(11).Muted().Ellipsis()
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("common.cancel")).Ghost().Clicked() {
				f.restoreOpen = false
			}
			if ui.Button(c, i18n.T("git.backup.restore")).Destructive().Clicked() {
				f.applyRestore()
			}
		})
}

func (f *Feature) applyRestore() {
	entry := f.restoreTarget
	store := f.backupsStore()
	if store == nil {
		f.restoreOpen = false
		f.failMsg(f.deps.I18n.T("git.noBackup"))
		return
	}
	f.async(func() {
		err := store.Restore(entry)
		f.post(func() {
			f.restoreOpen = false
			if err != nil {
				f.fail(err)
				return
			}
			f.toaster.Show(f.deps.I18n.T("git.backup.restored"), "", ui.ToastSuccess)
			f.needReload = true
			f.invalidate()
		})
	})
}

// ---------------------------------------------------------------------------
// 共用小件
// ---------------------------------------------------------------------------

func (f *Feature) diffLine(c ui.C, label, oldValue, newValue string) {
	i18n := f.deps.I18n
	if oldValue == "" {
		oldValue = i18n.T("git.diff.none")
	}
	if newValue == "" {
		newValue = i18n.T("git.diff.none")
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, label).FontSize(11).Muted()
		ui.Text(c, oldValue).FontSize(11).Ellipsis()
		ui.Text(c, newValue).FontSize(11).Ellipsis()
	})
}
