package git

// keyTemplate 是「快速生成」用的预设密钥。
type keyTemplate struct {
	ID       string
	Name     string // 文件名
	Type     string // ed25519 / rsa
	Bits     int
	Comment  string
	TitleKey string
}

// quickKeyTemplates 返回预设的常见平台密钥。
//
// 默认 Ed25519：生成快、密钥短；额外保留一个 RSA 4096 供老服务器使用。
func quickKeyTemplates() []keyTemplate {
	return []keyTemplate{
		{ID: "github-personal", Name: "id_ed25519_github", Type: "ed25519", Comment: "GitHub 个人", TitleKey: "git.key.tpl.github"},
		{ID: "github-work", Name: "id_ed25519_github_work", Type: "ed25519", Comment: "GitHub 工作", TitleKey: "git.key.tpl.githubWork"},
		{ID: "gitlab", Name: "id_ed25519_gitlab", Type: "ed25519", Comment: "GitLab", TitleKey: "git.key.tpl.gitlab"},
		{ID: "gitee", Name: "id_ed25519_gitee", Type: "ed25519", Comment: "Gitee", TitleKey: "git.key.tpl.gitee"},
		{ID: "bitbucket", Name: "id_ed25519_bitbucket", Type: "ed25519", Comment: "Bitbucket", TitleKey: "git.key.tpl.bitbucket"},
		{ID: "rsa", Name: "id_rsa_4096", Type: "rsa", Bits: 4096, Comment: "RSA 4096", TitleKey: "git.key.tpl.rsa"},
	}
}

func keyTemplateByID(id string) (keyTemplate, bool) {
	for _, tpl := range quickKeyTemplates() {
		if tpl.ID == id {
			return tpl, true
		}
	}
	return keyTemplate{}, false
}

// hostTemplate 是「一键配置」用的预设 Host。
type hostTemplate struct {
	ID       string
	Host     string
	HostName string
	User     string
	Port     string
	KeyID    string
	TitleKey string
}

// quickHostTemplates 返回预设的 Host 配置。
func quickHostTemplates() []hostTemplate {
	return []hostTemplate{
		{ID: "github", Host: "github.com", HostName: "github.com", User: "git", KeyID: "github-personal", TitleKey: "git.ssh.tpl.github"},
		{ID: "github-work", Host: "github-work", HostName: "github.com", User: "git", KeyID: "github-work", TitleKey: "git.ssh.tpl.githubWork"},
		{ID: "gitlab", Host: "gitlab.com", HostName: "gitlab.com", User: "git", KeyID: "gitlab", TitleKey: "git.ssh.tpl.gitlab"},
		{ID: "gitee", Host: "gitee.com", HostName: "gitee.com", User: "git", KeyID: "gitee", TitleKey: "git.ssh.tpl.gitee"},
		{ID: "bitbucket", Host: "bitbucket.org", HostName: "bitbucket.org", User: "git", KeyID: "bitbucket", TitleKey: "git.ssh.tpl.bitbucket"},
	}
}
