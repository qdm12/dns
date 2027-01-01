package recorddrop

type Logger interface {
	Log(s string)
}

type Metrics interface {
	RecordsDroppedInc(recordType string)
}
