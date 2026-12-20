package vemail

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
)

type ContentType string

const (
	ContentTypeText ContentType = "text/plain"
	ContentTypeHTML ContentType = "text/html"
)

type Message struct {
	From        string
	To          []string
	CC          []string
	BCC         []string
	Subject     string
	Body        string
	ContentType ContentType
}

func (m Message) Validate() error {
	if err := validateAddress(m.From); err != nil {
		return fmt.Errorf("invalid sender: %w", err)
	}

	if len(m.To)+len(m.CC)+len(m.BCC) == 0 {
		return errors.New("at least one recipient is required")
	}

	if err := validateAddresses(m.To); err != nil {
		return fmt.Errorf("invalid To recipient: %w", err)
	}

	if err := validateAddresses(m.CC); err != nil {
		return fmt.Errorf("invalid CC recipient: %w", err)
	}

	if err := validateAddresses(m.BCC); err != nil {
		return fmt.Errorf("invalid BCC recipient: %w", err)
	}

	if strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("invalid subject")
	}

	switch m.ContentType {
	case ContentTypeText, ContentTypeHTML:
	default:
		return errors.New("invalid content type")
	}

	return nil
}

func (m Message) Recipients() []string {
	recipients := make(
		[]string,
		0,
		len(m.To)+len(m.CC)+len(m.BCC),
	)

	recipients = append(recipients, m.To...)
	recipients = append(recipients, m.CC...)
	recipients = append(recipients, m.BCC...)

	return recipients
}

func validateAddresses(addresses []string) error {
	for _, address := range addresses {
		if err := validateAddress(address); err != nil {
			return err
		}
	}

	return nil
}

func validateAddress(address string) error {
	if strings.ContainsAny(address, "\r\n") {
		return errors.New("invalid email address")
	}

	parsed, err := mail.ParseAddress(address)
	if err != nil {
		return err
	}

	if parsed.Address != address {
		return errors.New("only plain email addresses are supported")
	}

	return nil
}
