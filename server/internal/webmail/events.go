package webmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// EventFrame is one frame forwarded to a browser SSE connection.
type EventFrame struct {
	Name string
	Data any
}

// Subscription is one browser connection to a mailbox event stream.
type Subscription struct {
	Events <-chan EventFrame
	broker *eventBroker
	ch     chan EventFrame
	once   sync.Once
}

// Close removes the subscriber. The upstream EventSource is cancelled when the
// last subscriber for a mailbox disconnects.
func (s *Subscription) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.broker.remove(s.ch)
	})
}

type eventHub struct {
	svc     *Service
	mu      sync.Mutex
	brokers map[string]*eventBroker
}

func newEventHub(svc *Service) *eventHub {
	return &eventHub{svc: svc, brokers: map[string]*eventBroker{}}
}

type eventBroker struct {
	svc     *Service
	mailbox *mail.Mailbox

	mu          sync.Mutex
	accountID   string
	subscribers map[chan EventFrame]struct{}
	cancel      context.CancelFunc
	running     bool
	states      map[string]string
}

func (h *eventHub) subscribe(mb *mail.Mailbox, accountID string) *Subscription {
	h.mu.Lock()
	broker := h.brokers[mb.ID]
	if broker == nil {
		broker = &eventBroker{
			svc:         h.svc,
			mailbox:     mb,
			accountID:   accountID,
			subscribers: map[chan EventFrame]struct{}{},
			states:      map[string]string{},
		}
		h.brokers[mb.ID] = broker
	}
	h.mu.Unlock()

	broker.mu.Lock()
	if !broker.running {
		ctx, cancel := context.WithCancel(context.Background())
		broker.cancel = cancel
		broker.running = true
		go broker.run(ctx)
	}
	ch := make(chan EventFrame, 16)
	broker.subscribers[ch] = struct{}{}
	broker.mu.Unlock()
	return &Subscription{Events: ch, broker: broker, ch: ch}
}

func (b *eventBroker) remove(ch chan EventFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subscribers[ch]; !ok {
		return
	}
	delete(b.subscribers, ch)
	close(ch)
	if len(b.subscribers) == 0 && b.cancel != nil {
		b.cancel()
		b.cancel = nil
		b.running = false
	}
}

func (b *eventBroker) publish(frame EventFrame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subscribers {
		select {
		case ch <- frame:
		default:
			// A slow tab misses intermediate states; the next state event or
			// the reconnect changes cursor repairs it.
		}
	}
}

func (b *eventBroker) handle(changed map[string]string) error {
	b.mu.Lock()
	for kind, state := range changed {
		b.states[kind] = state
	}
	b.mu.Unlock()
	b.publish(EventFrame{Name: "state", Data: StateEvent{Type: "StateChange", Changed: changed}})
	return nil
}

func (b *eventBroker) run(ctx context.Context) {
	backoff := time.Second
	for {
		err := b.svc.client.EventSource(ctx, b.mailbox.Address, b.accountID, b.handle)
		if ctx.Err() != nil {
			return
		}
		if b.svc.log != nil {
			b.svc.log.Warn("webmail: eventsource disconnected", "mailbox", b.mailbox.ID, "error", err)
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

// Subscribe starts (or joins) the single upstream EventSource for the mailbox,
// then returns the baseline/changes frame the browser should apply first.
func (s *Service) Subscribe(ctx context.Context, mb *mail.Mailbox, emailState, mailboxState string) (*EventCatchup, *Subscription, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, nil, err
	}
	subscription := s.hub.subscribe(mb, account.AccountID)

	if emailState != "" && mailboxState != "" {
		changes, err := s.catchupChanges(ctx, mb, account.AccountID, emailState, mailboxState)
		if err == nil {
			return &EventCatchup{Event: "changes", Data: changes}, subscription, nil
		}
		if !errors.Is(err, ErrCannotCalculateChanges) {
			subscription.Close()
			return nil, nil, err
		}
	}
	baseline, err := s.baseline(ctx, mb, account.AccountID)
	if err != nil {
		subscription.Close()
		return nil, nil, err
	}
	return &EventCatchup{Event: "baseline", Data: baseline}, subscription, nil
}

func (s *Service) baseline(ctx context.Context, mb *mail.Mailbox, accountID string) (*BaselineEvent, error) {
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Mailbox/get", Args: map[string]any{
			"accountId":  accountID,
			"properties": mailboxProperties,
		}},
		{Name: "Email/get", Args: map[string]any{
			"accountId": accountID,
			"ids":       []string{},
		}},
	})
	if err != nil {
		return nil, err
	}
	mailboxes, mailboxState, err := parseMailboxGet(responses[0])
	if err != nil {
		return nil, err
	}
	resp := responses[1]
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != "Email/get" {
		return nil, fmt.Errorf("%w: expected Email/get", ErrUpstream)
	}
	var emailGet jmapEmailGet
	if err := json.Unmarshal(resp.Args, &emailGet); err != nil {
		return nil, fmt.Errorf("%w: decode baseline email state: %v", ErrUpstream, err)
	}
	return &BaselineEvent{
		MailboxState: mailboxState,
		EmailState:   emailGet.State,
		Mailboxes:    mailboxes,
	}, nil
}

func (s *Service) catchupChanges(ctx context.Context, mb *mail.Mailbox, accountID, emailState, mailboxState string) (*ChangesEvent, error) {
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Email/changes", Args: map[string]any{
			"accountId":  accountID,
			"sinceState": emailState,
		}},
		{Name: "Mailbox/changes", Args: map[string]any{
			"accountId":  accountID,
			"sinceState": mailboxState,
		}},
	})
	if err != nil {
		return nil, err
	}
	emailChanges, err := parseChanges(responses[0], "Email/changes")
	if err != nil {
		return nil, err
	}
	mailboxChanges, err := parseChanges(responses[1], "Mailbox/changes")
	if err != nil {
		return nil, err
	}
	return &ChangesEvent{
		EmailState:   emailChanges.NewState,
		MailboxState: mailboxChanges.NewState,
		Email:        emailChanges,
		Mailbox:      mailboxChanges,
	}, nil
}

func parseChanges(resp MethodResponse, method string) (*Changes, error) {
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != method {
		return nil, fmt.Errorf("%w: expected %s, got %s", ErrUpstream, method, resp.Name)
	}
	var payload JMAPChanges
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode %s: %v", ErrUpstream, method, err)
	}
	if payload.Created == nil {
		payload.Created = []string{}
	}
	if payload.Updated == nil {
		payload.Updated = []string{}
	}
	if payload.Destroyed == nil {
		payload.Destroyed = []string{}
	}
	return &Changes{
		OldState:          payload.OldState,
		NewState:          payload.NewState,
		HasMoreChanges:    payload.HasMoreChanges,
		Created:           payload.Created,
		Updated:           payload.Updated,
		Destroyed:         payload.Destroyed,
		UpdatedProperties: payload.UpdatedProperties,
	}, nil
}
