package telemetry

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"sc-telemetry-bridge/internal/config"
	"sc-telemetry-bridge/internal/pb"
)

type State string

const (
	StateNoPassphrase State = "no_passphrase"
	StateConnecting   State = "connecting"
	StateConnected    State = "connected"
	StateGameOffline  State = "game_offline"
	StateAuthFailed   State = "auth_failed"
	StateError        State = "error"
)

type Status struct {
	State   State     `json:"state"`
	Message string    `json:"message,omitempty"`
	Since   time.Time `json:"since"`
}

const (
	staleAfter = 15 * time.Second
	maxBackoff = 30 * time.Second
)

var ErrNotConnected = errors.New("not connected to the game")

type Client struct {
	// OnFrame, when set before Run, sees every frame in order, and nil when the stream ends.
	OnFrame func(*pb.TelemetryStreamResponse)

	cfg    func() config.Config
	latest atomic.Pointer[pb.TelemetryStreamResponse]
	kick   chan struct{}

	mu     sync.RWMutex
	status Status
	api    pb.GameTelemetryServiceClient
}

func New(cfg func() config.Config) *Client {
	return &Client{cfg: cfg, kick: make(chan struct{}, 1), status: Status{State: StateConnecting, Since: time.Now()}}
}

// Latest returns the most recent frame, or nil while disconnected.
func (c *Client) Latest() *pb.TelemetryStreamResponse { return c.latest.Load() }

func (c *Client) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

// Reconnect drops the current stream and connects again with the current config.
func (c *Client) Reconnect() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (c *Client) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		cfg := c.cfg()
		var wait time.Duration
		if cfg.Passphrase == "" {
			c.setStatus(StateNoPassphrase, "Enter the Game Telemetry Passphrase from the game's Comms options")
			wait = time.Hour
		} else {
			gotFrames, err := c.session(ctx, cfg)
			if gotFrames {
				backoff = time.Second
			}
			wait = backoff
			backoff = min(backoff*2, maxBackoff)
			switch status.Code(err) {
			case codes.Unauthenticated:
				c.setStatus(StateAuthFailed, "The game rejected the passphrase; copy the current one from the game's Comms options")
				wait = time.Hour
			case codes.Unavailable, codes.DeadlineExceeded:
				c.setStatus(StateGameOffline, "Game not running or Game Telemetry is off")
			case codes.Canceled:
				c.setStatus(StateConnecting, "Reconnecting")
				wait = 0
			default:
				c.setStatus(StateError, err.Error())
			}
		}
		select {
		case <-ctx.Done():
		case <-c.kick:
			backoff = time.Second
		case <-time.After(wait):
		}
	}
}

func (c *Client) session(ctx context.Context, cfg config.Config) (gotFrames bool, err error) {
	conn, err := grpc.NewClient(cfg.GameAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return false, err
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+cfg.Passphrase))
	defer cancel()
	go func() {
		select {
		case <-ctx.Done():
		case <-c.kick:
			cancel()
		}
	}()

	api := pb.NewGameTelemetryServiceClient(conn)
	c.setStatus(StateConnecting, "Connecting to "+cfg.GameAddress)
	stream, err := api.TelemetryStream(ctx, &pb.TelemetryStreamRequest{})
	if err != nil {
		return false, err
	}

	stale := time.AfterFunc(staleAfter, cancel)
	defer stale.Stop()
	defer func() {
		c.latest.Store(nil)
		if c.OnFrame != nil {
			c.OnFrame(nil)
		}
		c.mu.Lock()
		c.api = nil
		c.mu.Unlock()
	}()

	var contract *pb.ActorContract
	for {
		frame, err := stream.Recv()
		if err != nil {
			if ctx.Err() != nil && status.Code(err) == codes.Canceled {
				return gotFrames, status.Error(codes.Canceled, "stream restarted")
			}
			return gotFrames, err
		}
		stale.Reset(staleAfter)
		contract = keepContract(frame, contract)
		c.latest.Store(frame)
		if c.OnFrame != nil {
			c.OnFrame(frame)
		}
		if !gotFrames {
			gotFrames = true
			c.mu.Lock()
			c.api = authed{api, cfg.Passphrase}
			c.mu.Unlock()
			c.setStatus(StateConnected, "")
		}
	}
}

// keepContract fills in the tracked contract's details, which the game sends only once per revision.
func keepContract(f *pb.TelemetryStreamResponse, last *pb.ActorContract) *pb.ActorContract {
	tc := f.GetActor().GetState().GetTrackedContract()
	switch {
	case tc == nil:
		return nil
	case tc.Details != nil:
		return tc
	case last != nil && last.GetRevision() == tc.GetRevision():
		tc.Details = last.Details
		return last
	}
	return nil
}

// API returns a client for unary calls on the live connection.
func (c *Client) API() (pb.GameTelemetryServiceClient, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.api == nil {
		return nil, ErrNotConnected
	}
	return c.api, nil
}

func (c *Client) setStatus(s State, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status.State != s || c.status.Message != msg {
		c.status = Status{State: s, Message: msg, Since: time.Now()}
	}
}

type authed struct {
	pb.GameTelemetryServiceClient
	passphrase string
}

func (a authed) ctx(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+a.passphrase)
}

func (a authed) TriggerGameAction(ctx context.Context, in *pb.TriggerGameActionRequest, opts ...grpc.CallOption) (*pb.TriggerGameActionResponse, error) {
	return a.GameTelemetryServiceClient.TriggerGameAction(a.ctx(ctx), in, opts...)
}

func (a authed) ListTriggerableActions(ctx context.Context, in *pb.ListTriggerableActionsRequest, opts ...grpc.CallOption) (*pb.ListTriggerableActionsResponse, error) {
	return a.GameTelemetryServiceClient.ListTriggerableActions(a.ctx(ctx), in, opts...)
}
