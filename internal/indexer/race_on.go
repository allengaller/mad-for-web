//go:build race

package indexer

// raceEnabled marks -race builds: 绝对耗时预算在 race 下失真（~20x），跳过。
const raceEnabled = true
