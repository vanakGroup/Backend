package vemail

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wneessen/go-mail"
)

type SMTPSender struct {
	config SMTPConfig
}

var _ Sender = (*SMTPSender)(nil)

func NewSMTPSender(config SMTPConfig) (*SMTPSender, error) {
	if strings.TrimSpace(config.Host) == "" {
		return nil, errors.New("smtp host is required")
	}

	if config.Port <= 0 || config.Port > 65535 {
		return nil, errors.New("invalid smtp port")
	}

	if config.Username == "" {
		return nil, errors.New("smtp username is required")
	}

	if config.Password == "" {
		return nil, errors.New("smtp password is required")
	}

	if config.Timeout <= 0 {
		return nil, errors.New("smtp timeout must be positive")
	}

	switch config.TLSMode {
	case TLSModeImplicit, TLSModeSTARTTLS:
	default:
		return nil, errors.New("invalid smtp tls mode")
	}

	return &SMTPSender{
		config: config,
	}, nil
}

func (s *SMTPSender) Send(
	ctx context.Context,
	message Message,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := message.Validate(); err != nil {
		return fmt.Errorf("invalid email message: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()

	msg, err := s.mapToMailMessage(message)
	if err != nil {
		return fmt.Errorf("build email message: %w", err)
	}

	client, err := s.newClient()
	if err != nil {
		return fmt.Errorf("create smtp client: %w", err)
	}

	if err := client.DialAndSendWithContext(ctx, msg); err != nil {
		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

func (s *SMTPSender) newClient() (*mail.Client, error) {
	options := []mail.Option{
		mail.WithPort(s.config.Port),
		mail.WithUsername(s.config.Username),
		mail.WithPassword(s.config.Password),
		mail.WithSMTPAuth(mail.SMTPAuthPlain),
		mail.WithTimeout(s.config.Timeout),
		mail.WithTLSPolicy(mail.TLSMandatory),
	}

	if s.config.TLSMode == TLSModeImplicit {
		options = append(options, mail.WithSSL())
	}

	return mail.NewClient(s.config.Host, options...)
}

func (s *SMTPSender) mapToMailMessage(
	message Message,
) (*mail.Msg, error) {
	msg := mail.NewMsg()

	if err := msg.From(message.From); err != nil {
		return nil, fmt.Errorf("set sender: %w", err)
	}

	if len(message.To) > 0 {
		if err := msg.To(message.To...); err != nil {
			return nil, fmt.Errorf("set To recipients: %w", err)
		}
	}

	if len(message.CC) > 0 {
		if err := msg.Cc(message.CC...); err != nil {
			return nil, fmt.Errorf("set CC recipients: %w", err)
		}
	}

	if len(message.BCC) > 0 {
		if err := msg.Bcc(message.BCC...); err != nil {
			return nil, fmt.Errorf("set BCC recipients: %w", err)
		}
	}

	msg.Subject(message.Subject)

	switch message.ContentType {
	case ContentTypeText:
		msg.SetBodyString(mail.TypeTextPlain, message.Body)

	case ContentTypeHTML:
		msg.SetBodyString(mail.TypeTextHTML, message.Body)

	default:
		return nil, errors.New("unsupported content type")
	}

	return msg, nil
}
