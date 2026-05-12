package hello_math

import (
	"fmt"
	"testing"
)

//给你一个整数数组 nums，有一个大小为 k 的滑动窗口从数组
//的最左侧移动到数组的最右侧。你只可以看到在滑动窗口内的
//k 个数字。滑动窗口每次只向右移动一位。
//返回 滑动窗口中的最大值 。

func TestMaxSlidingWindow(t *testing.T) {
	res := maxSlidingWindow([]int{1, 3, -1, -3, 5, 3, 6, 7}, 3)
	fmt.Printf("%v\n", res)
}

func maxSlidingWindow(nums []int, k int) []int {
	n := len(nums)
	if n == 0 || k == 0 {
		return []int{}
	}
	dqueue := make([]int, 0, len(nums))
	res := make([]int, 0, len(nums))
	for i := 0; i < n; i++ {
		// 1. 将队列中大于当前元素的都出队
		for len(dqueue) > 0 && nums[i] > nums[dqueue[len(dqueue)-1]] {
			dqueue = dqueue[:len(dqueue)-1]
		}
		// 2. 将当前元素入队列
		dqueue = append(dqueue, i)

		// 3. 判断队列头是否需要出队
		if (i - dqueue[0]) >= k {
			dqueue = dqueue[1:]
		}

		// 4. 记录结果
		res = append(res, dqueue[0])
	}
	return res
}
