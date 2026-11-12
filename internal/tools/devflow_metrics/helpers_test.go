package devflow_metrics

// all 是「全部为真」：把 a \&\& b \&\& c 写成参数列表，测试函数的圈复杂度不随断言条数涨。
func all(bs ...bool) bool {
	for _, b := range bs {
		if !b {
			return false
		}
	}
	return true
}

// anyOf 是「任一为真」。
func anyOf(bs ...bool) bool {
	for _, b := range bs {
		if b {
			return true
		}
	}
	return false
}
