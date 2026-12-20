package vqueue

type Message struct {
	Topic   string
	Key     string
	Value   []byte
	Headers []Header
}

type Header struct {
	Key   string
	Value []byte
}
