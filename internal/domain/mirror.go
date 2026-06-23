package domain

const DefaultMirror = "https://mirrors.aliyun.com"

type MirrorOption struct{ Name, URL string }

func MirrorOptions() []MirrorOption {
	return []MirrorOption{
		{Name: "阿里云（默认）", URL: DefaultMirror},
		{Name: "Debian 官方", URL: "https://deb.debian.org"},
	}
}
