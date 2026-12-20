package vemail

import "time"

type TLSMode string

const (
	TLSModeImplicit TLSMode = "implicit"
	TLSModeSTARTTLS TLSMode = "starttls"
)

type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	Timeout  time.Duration
	TLSMode  TLSMode
}
