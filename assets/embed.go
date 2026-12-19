// Package assets 内嵌随程序分发的静态资源。
//
// 只放「随版本一起发布、运行期只读」的内容：i18n 词典、速查手册 JSON、推荐软件 md、图标。
// 用户可覆盖的同名文件放在数据目录（见 core.Paths），加载顺序为「数据目录 > 内嵌」。
package assets

import "embed"

// I18n 是 assets/i18n/<lang>.json 词典。
//
//go:embed i18n/*.json
var I18n embed.FS

// UpdatePubKey 是更新 feed 的 Ed25519 公钥（base64，32 字节）。
//
// 与发布流程的签名私钥成对：客户端只认这把公钥，私钥丢失等于所有已发布版本
// 再也收不到更新（见 docs/更新检查.md）。
//
//go:embed update-pubkey.txt
var UpdatePubKey string

// AppIcon 是主程序图标（1024×1024 像素画）。
//
// 运行期只有托盘要用它：托盘图标必须是主 logo 的缩略版，另画一套会与窗口/安装包
// 图标对不上。viva.toml 的 icon 指同一份文件。
//
//go:embed app-icon.png
var AppIcon []byte

// Manual 是 assets/manual/<category>.json 速查手册。
//
//go:embed manual/*.json
var Manual embed.FS

// Recommend 是 assets/recommend/software.md 推荐软件列表。
//
//go:embed recommend/software.md
var Recommend embed.FS

// H5 是设备互联的手机端静态页面（含本地 Vue/Axios）。
//
//go:embed h5
var H5 embed.FS

// Emoji 是微信内置表情（109 个 PNG）与 manifest.json。
//
//go:embed emoji
var Emoji embed.FS

// Sticker 是切格后的表情包小图与 manifest.json。
//
//go:embed sticker
var Sticker embed.FS

// Music 是内置的消息提示音（didi.mp3 / keke.mp3）。
//
//go:embed music/*.mp3
var Music embed.FS
