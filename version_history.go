// Package devbox 是模块根包，目前只承载随二进制内嵌的版本迭代记录。
//
// 记录文件放在仓库根目录，方便和 viva.toml 的版本号一起维护；
// 通过 go:embed 打进二进制，发行版只带 exe 也能在「关于」里查看历史更新。
package devbox

import _ "embed"

// VersionHistoryJSON 是根目录 ver-history.json 的原始内容。
//
//go:embed ver-history.json
var VersionHistoryJSON []byte
