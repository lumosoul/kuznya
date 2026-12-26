package bench

// Заранее известные ответы. Получены командой
// go test ./internal/bench -run Answers -update
// и одинаковы на всех процессорах.

const (
	fmaAnswer      uint64 = 0x89a7d62d68ffaeb5
	fmaShortAnswer uint64 = 0xa01a758bc6d3fb26
	cryptoAnswer   uint64 = 0xbb0f372587882410
	cryptoTag      uint64 = 0x680eedd5a7a1096f
)

var traceAnswers = [64]uint64{
	0xdc4bf779d61ae8d3, 0x4885dc9527458420, 0x8773dae7bf4aea17, 0xcfe2970d8bb83233,
	0xd530eb9630973af2, 0xd9301db33dcbf44b, 0x48f2d3213abaa51e, 0x1e5c43d6c4c9d15d,
	0x6eabbbc4788f0898, 0x503c978f72082f0c, 0x451736a20ea2fbc5, 0xa09f9f4a026ccaa2,
	0xcdcb839621dc2d27, 0x81068caf4e825799, 0xdf66b75c19425d7b, 0x83b654f65b2706fb,
	0x8f2456c4e97c9b40, 0xe895fadd6b0fe012, 0x1816a0eccd0357ab, 0x1f176940716d8fc0,
	0x356e4ff5715e600e, 0x424baea1bab6e182, 0xc8ed687614fc129a, 0x4d7f2a42a77eb036,
	0x064423e415d470b2, 0x8cf66a65f6c27b9f, 0x201ac5cc77d32751, 0x4aee8c08989ed206,
	0x3a0033f343b287e4, 0x034cdaaaaedec0d0, 0xc9c35e5e785ffacc, 0xccae877e0c9e8c26,
	0xee83206d662bcc2a, 0xd259bd6d58390e9f, 0x2e1a08b3d79eab3a, 0x5d08f23d7fac9e41,
	0xc5934f598e434754, 0x4bbd16f3f1210548, 0xa4e33bfeba623503, 0x8f989ae6923384b1,
	0x6ba2594eb48da9f4, 0x31cc38dbdf65e623, 0x8c6de6637c7cb81c, 0x0fe28a4f48ae3eb9,
	0x478c5876cb51d7e3, 0x3590ea935b7e5141, 0x54690ef1d3cb4711, 0x8a80ceb9883ac468,
	0x1ec56ade110f023e, 0x4509c2fe17cbc247, 0x830929123a51c88d, 0xa00f1e10b92387ed,
	0xa9bced90e86dd621, 0x00f6f61c5e34e883, 0xd1d40ffb320d54b0, 0x7ad88c81abf93bcf,
	0xc6dac4787ed1a519, 0xec053db5849ba9ea, 0x6ec661d5a1bcd503, 0x3f7ae6ffad45ca7d,
	0x9bee747012f94332, 0x3b1fcf369f56b2e3, 0x16cd9dd06812557b, 0x8671195951dc8f15,
}
