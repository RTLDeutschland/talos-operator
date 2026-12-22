package handler

import (
	"context"
	"sync"
	"time"

	"k8s.io/client-go/util/workqueue"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
)

var _ handler.EventHandler = &DebounceClusterHandler{}

// DebounceClusterHandler implements a handler that receives Node update and debounces them for eventual Cluster reconciliation.
type DebounceClusterHandler struct {
	DebounceDuration time.Duration

	mu      sync.Mutex
	bounces map[client.ObjectKey]*time.Timer
}

func (h *DebounceClusterHandler) schedule(
	key client.ObjectKey,
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.bounces == nil {
		h.bounces = make(map[client.ObjectKey]*time.Timer)
	}
	if existing, ok := h.bounces[key]; ok {
		existing.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(h.DebounceDuration, func() {
		wq.Add(
			reconcile.Request{
				NamespacedName: key,
			},
		)

		h.mu.Lock()
		defer h.mu.Unlock()
		if h.bounces[key] == timer {
			delete(h.bounces, key)
		}
	})
	h.bounces[key] = timer
}

func (h *DebounceClusterHandler) handle(
	_ context.Context,
	obj client.Object,
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	node := obj.(*talosv1alpha1.Node)
	key := client.ObjectKey{Name: node.Spec.ClusterRef, Namespace: node.Namespace}
	h.schedule(key, wq)
}

func (h *DebounceClusterHandler) Create(
	ctx context.Context,
	ev event.TypedCreateEvent[client.Object],
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	h.handle(ctx, ev.Object, wq)
}

func (h *DebounceClusterHandler) Update(
	ctx context.Context,
	ev event.TypedUpdateEvent[client.Object],
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	h.handle(ctx, ev.ObjectOld, wq)
	h.handle(ctx, ev.ObjectNew, wq)
}

func (h *DebounceClusterHandler) Delete(
	ctx context.Context,
	ev event.TypedDeleteEvent[client.Object],
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	h.handle(ctx, ev.Object, wq)
}

func (h *DebounceClusterHandler) Generic(
	ctx context.Context,
	ev event.GenericEvent,
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	h.handle(ctx, ev.Object, wq)
}
