package handler

import (
	"context"
	"time"

	sync_map "github.com/zolstein/sync-map"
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
	Client           client.Client
	DebounceDuration time.Duration

	bounces sync_map.Map[string, *time.Timer]
}

func (h *DebounceClusterHandler) add(
	clusterName string,
	clusterNamespace string,
	timer *time.Timer,
) {
	h.forget(clusterName, clusterNamespace)
	h.bounces.Store(clusterName+":"+clusterNamespace, timer)
}

func (h *DebounceClusterHandler) forget(clusterName string, clusterNamespace string) {
	if existing, ok := h.bounces.Load(clusterName + ":" + clusterNamespace); ok {
		existing.Stop()
		h.bounces.Delete(clusterName + ":" + clusterNamespace)
	}
}

func (h *DebounceClusterHandler) handle(
	ctx context.Context,
	obj client.Object,
	wq workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	node := obj.(*talosv1alpha1.Node)
	cluster := &talosv1alpha1.Cluster{}
	err := h.Client.Get(
		ctx,
		client.ObjectKey{Name: node.Spec.ClusterRef, Namespace: node.Namespace},
		cluster,
	)
	if err != nil {
		return
	}
	h.add(cluster.Name, cluster.Namespace, time.AfterFunc(h.DebounceDuration, func() {
		wq.Add(
			reconcile.Request{
				NamespacedName: client.ObjectKey{Name: cluster.Name, Namespace: cluster.Namespace},
			},
		)
	}))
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
