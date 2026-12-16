package controller

import (
	"time"

	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
	tconfig "github.com/siderolabs/talos/pkg/machinery/config"
	tconstants "github.com/siderolabs/talos/pkg/machinery/constants"
)

// Requeue intervals.
const (
	Requeue1s  = 1 * time.Second
	Requeue5s  = 5 * time.Second
	Requeue10s = 10 * time.Second
)

// Node role shorthands.
const (
	Controlplane = NodeRoleControlplane
	Worker       = NodeRoleWorker
)

// ConnectionRefusedError is used to identify connection refused errors.
const ConnectionRefusedError = "connect: connection refused"

// Default Kubernetes version used if not specified in the cluster spec.
const DefaultKubernetesVersion = "v" + tconstants.DefaultKubernetesVersion

// REMINDER(release): update the following

// Default Talos version used if not specified in the cluster spec.
var DefaultTalosVersionContract = tconfig.TalosVersion1_14
