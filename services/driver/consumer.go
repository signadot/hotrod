package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dnwe/otelsarama"
	"github.com/signadot/hotrod/pkg/baggageutils"
	"github.com/signadot/hotrod/pkg/cartype"
	"github.com/signadot/hotrod/pkg/config"
	"github.com/signadot/hotrod/pkg/log"
	"github.com/signadot/hotrod/pkg/notifications"
	"github.com/signadot/routesapi/go-routesapi"
	"github.com/signadot/routesapi/go-routesapi/watched"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.4.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"

	"github.com/IBM/sarama"
)

// Consumer represents a Sarama consumer group consumer
type Consumer struct {
	tracer       trace.Tracer
	logger       log.Factory
	routing      watched.BaselineWatched
	driverStore  *driverStore
	bestETA      *bestETA
	notification notifications.Interface
	ready        chan bool
}

func newConsumer(ctx context.Context, tracerProvider trace.TracerProvider,
	logger log.Factory) *Consumer {
	// create a routesapi baseline watched instance
	// TODO: remove this in case we're not running with Signadot
	//
	// Virtual workloads are excluded: shouldProcess treats "no routing rule"
	// as "the baseline handles it", which is exactly what a virtual workload
	// means.
	routing, err := watched.BaselineWatchedFromEnv(&routesapi.ClientInfo{
		EnableVirtualWorkloads: false,
	})
	if err != nil {
		panic(err)
	}

	tracer := tracerProvider.Tracer("driver")
	return &Consumer{
		tracer:       tracer,
		logger:       logger,
		routing:      routing,
		driverStore:  newDriverStore(tracer, logger),
		bestETA:      newBestETA(tracerProvider, tracer, logger),
		notification: notifications.NewNotificationHandler(tracerProvider, logger),
		ready:        make(chan bool),
	}
}

// Setup is run at the beginning of a new session, before ConsumeClaim
func (consumer *Consumer) Setup(sarama.ConsumerGroupSession) error {
	// Mark the consumer as ready
	close(consumer.ready)
	return nil
}

// Cleanup is run at the end of a session, once all ConsumeClaim goroutines have exited
func (consumer *Consumer) Cleanup(sarama.ConsumerGroupSession) error {
	return nil
}

// ConsumeClaim must start a consumer loop of ConsumerGroupClaim's Messages().
func (consumer *Consumer) ConsumeClaim(session sarama.ConsumerGroupSession, claim sarama.ConsumerGroupClaim) error {
	for {
		select {
		case message, ok := <-claim.Messages():
			if !ok {
				consumer.logger.Bg().Error("message channel was closed")
				return nil
			}
			session.MarkMessage(message, "")
			consumer.processDispatchRequest(message)
		case <-session.Context().Done():
			return nil
		}
	}
}

func (consumer *Consumer) shouldProcess(routingKey string) bool {
	if sbName := config.SignadotSandboxName(); sbName != "" {
		return consumer.routing.RoutesTo(routingKey, sbName)
	}
	return consumer.routing.Get(routingKey) == nil
}

func (consumer *Consumer) processDispatchRequest(msg *sarama.ConsumerMessage) {
	// Extract tracing info from message
	ctx := otel.GetTextMapPropagator().Extract(context.Background(), otelsarama.NewConsumerMessageCarrier(msg))

	// should we process this message?
	routingKey := baggageutils.GetRoutingKey(ctx)

	if !consumer.shouldProcess(routingKey) {
		// this message is not intended for us
		return
	}

	// extract the request context
	reqContext, err := baggageutils.ExtractRequestContext(ctx)
	if err != nil {
		consumer.logger.For(ctx).Error("cannot extract request context from baggage", zap.Error(err))
		return
	}
	if reqContext == nil {
		consumer.logger.For(ctx).Error("empty request context from baggage, ignoring request")
		return
	}

	ctx, span := consumer.tracer.Start(ctx, "ProcessDispatchRequest", trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(
		semconv.MessagingOperationProcess,
		attribute.
			Key("session.id").
			Int(int(reqContext.SessionID)),
	)
	defer span.End()

	// parse the message body
	var dispatchReq DispatchRequest
	err = json.Unmarshal(msg.Value, &dispatchReq)
	if err != nil {
		consumer.logger.For(ctx).Error("error decoding message body")
		span.SetStatus(codes.Error, err.Error())
		return
	}

	carType, err := cartype.Parse(string(dispatchReq.CarType))
	if err != nil {
		consumer.logger.For(ctx).Error("error parsing car type", zap.Error(err))
		span.SetStatus(codes.Error, err.Error())
		return
	}
	dispatchReq.CarType = carType

	// send a notification
	notificationCtx := consumer.notification.NotificationContext(
		reqContext, baggageutils.GetRoutingKey(ctx))
	consumer.notification.Store(ctx, &notifications.Notification{
		ID:        fmt.Sprintf("req-%d-finding-driver", reqContext.ID),
		Timestamp: time.Now(),
		Context:   notificationCtx,
		Body:      fmt.Sprintf("Finding an available %s driver", carType),
	})

	// find available drivers of the requested car type
	driverIDs := consumer.driverStore.FindDriverIDs(ctx, carType)

	// populate current driver's locations
	drivers, err := consumer.driverStore.GetDriversLocation(ctx, driverIDs, carType)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return
	}

	// get the driver with the best ETA
	bestDriver, err := consumer.bestETA.Get(ctx, &dispatchReq, drivers)
	if err != nil {
		consumer.logger.For(ctx).Error("error calculating best route", zap.Error(err))
		span.SetStatus(codes.Error, err.Error())
		return
	}

	// send a notification
	consumer.notification.Store(ctx, &notifications.Notification{
		ID:        fmt.Sprintf("req-%d-dispatched-driver", reqContext.ID),
		Timestamp: time.Now(),
		Context:   notificationCtx,
		Body:      fmt.Sprintf("Driver %s arriving in %s (%s)", bestDriver.DriverID, bestDriver.ETA.String(), carType),
	})
}
