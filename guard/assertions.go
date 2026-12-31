package guard

// AssertionLines는 'expect(' 나 'expect.'가 있는 줄의 번호다. 1부터 세고, 한 줄에 둘이면 두 번 나온다.
func AssertionLines(content []byte) ([]int, error) {
	s, err := scan(content)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, i := range s.expects() {
		out = append(out, s.toks[i].line+1)
	}
	return out, nil
}
