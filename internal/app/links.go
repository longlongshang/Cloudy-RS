package app

// The support page and feedback still refer to the original project.
const upstreamRepo = "nya-owo/cloudy"

// updateMirrors are the prefixes the updater fetches a release on GitHub
// through when GitHub does not answer: public GitHub proxies, measured
// reachable from China. Update downloads use the checksum GitHub gave
// directly, so a proxy only carries the bytes.
var updateMirrors = []string{
	"https://gh-proxy.com/",
	"https://ghfast.top/",
}

// feedbackBilibiliUID is the author's Bilibili account, whose private
// messages feedback goes to.
var feedbackBilibiliUID int64 = 229474180
