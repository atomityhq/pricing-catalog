package cloudrun

import (
	"fmt"
	"strings"
)

type classification struct {
	Workload       string
	Resource       string
	BillingModel   string
	State          string
	RegionTier     string
	GPUModel       string
	Redundancy     string
	CommitmentTerm string
	CommitmentType string
	StorageType    string
	NetworkType    string
	NetworkRoute   string
}

const (
	resourceCPU        = "cpu"
	resourceGPU        = "gpu"
	resourceMemory     = "memory"
	resourceStorage    = "storage"
	resourceRequests   = "requests"
	resourceNetwork    = "network"
	resourceCommitment = "commitment"
)

const (
	workloadService    = "service"
	workloadJob        = "job"
	workloadDelayedJob = "delayed_job"
	workloadInstance   = "instance"
	workloadWorkerPool = "worker_pool"
)

const (
	billingRequestBased  = "request_based"
	billingInstanceBased = "instance_based"
)

const (
	stateActive = "active"
	stateIdle   = "idle"

	tierOne = "tier_1"
	tierTwo = "tier_2"
)

const (
	gpuNvidiaL4         = "nvidia_l4"
	gpuNvidiaRTXPro6000 = "nvidia_rtx_pro_6000"

	redundancyZonal    = "zonal"
	redundancyNonZonal = "non_zonal"
)

func classifySKU(item sku) (classification, error) {
	family := item.Category.ResourceFamily
	group := item.Category.ResourceGroup
	item.Description = strings.Join(strings.Fields(item.Description), " ")

	var result classification
	var err error
	switch {
	case family == "Network":
		result, err = classifyNetwork(item)
	case family == "ApplicationServices" && group == "Compute":
		result, err = classifyCompute(item)
	case family == "ApplicationServices" && group == "EphemeralDisk":
		result, err = classifyStorage(item)
	default:
		return classification{}, fmt.Errorf(
			"unknown SKU %s: family=%s, group=%s",
			item.SKUID, family, group,
		)
	}
	if err != nil {
		return classification{}, fmt.Errorf("SKU %s: %w", item.SKUID, err)
	}
	return result, nil
}

func classifyNetwork(item sku) (classification, error) {
	result := classification{Resource: resourceNetwork}
	var prefix string
	switch item.Category.ResourceGroup {
	case "PremiumInternetEgress":
		result.NetworkType = "internet"
		prefix = "Cloud Run Network Internet Data Transfer Out "
	case "InterregionEgress":
		result.NetworkType = "inter_region"
		prefix = "Cloud Run Network Inter Region Data Transfer Out "
	case "PeeringOrInterconnectEgress":
		result.NetworkType = "carrier_peering"
		prefix = "Cloud Run Network Data Transfer Out via Carrier Peering Network - "
	case "IntraregionEgress":
		result.NetworkType = "intra_region"
	case "GoogleEgress":
		result.NetworkType = "google_api"
	case "LoadBalancing":
		result.NetworkType = "load_balancing"
	default:
		return classification{}, fmt.Errorf("unknown network group %q", item.Category.ResourceGroup)
	}

	if prefix != "" {
		route, ok := strings.CutPrefix(item.Description, prefix)
		if !ok || route == "" {
			return classification{}, fmt.Errorf("unknown network route: %s", item.Description)
		}
		result.NetworkRoute = route
	}
	return result, nil
}

func classifyCompute(item sku) (classification, error) {
	desc := item.Description

	switch {
	case strings.HasPrefix(desc, "Services "):
		return classifyService(desc)
	case strings.HasPrefix(desc, "Jobs "),
		strings.HasPrefix(desc, "Delayed Jobs "):
		return classifyJob(desc)
	case desc == "Requests":
		return classification{
			Workload:     workloadService,
			Resource:     resourceRequests,
			BillingModel: billingRequestBased,
		}, nil
	case strings.HasPrefix(desc, "Instances "):
		return classifyInstance(desc)
	case strings.HasPrefix(desc, "Worker Pools "):
		return classifyWorkerPool(desc)
	case strings.HasPrefix(desc, "NVIDIA "):
		return classifyGPU(desc)
	case strings.HasPrefix(desc, "Cloud Run Committed Use Discounts - "),
		strings.HasPrefix(desc, "Commitment - dollar based v1: Cloud Run "):
		return classifyCommitment(desc)
	default:
		return classification{}, fmt.Errorf("unknown compute SKU: %s", desc)
	}
}

func classifyStorage(item sku) (classification, error) {
	if !strings.HasPrefix(item.Description, "Ephemeral Storage in ") {
		return classification{}, fmt.Errorf("unknown storage SKU: %s", item.Description)
	}
	return classification{Resource: resourceStorage, StorageType: "ephemeral"}, nil
}

func classifyJob(desc string) (classification, error) {
	result := classification{
		BillingModel: billingInstanceBased,
	}
	switch {
	case strings.HasPrefix(desc, "Delayed Jobs "):
		result.Workload = workloadDelayedJob
	case strings.HasPrefix(desc, "Jobs "):
		result.Workload = workloadJob
	default:
		return classification{}, fmt.Errorf("unknown job SKU: %s", desc)
	}
	resource, err := classifyComputeResource(desc)
	if err != nil {
		return classification{}, err
	}
	result.Resource = resource
	return result, nil
}

func classifyService(desc string) (classification, error) {
	result := classification{
		Workload: workloadService,
	}
	resource, err := classifyComputeResource(desc)
	if err != nil {
		return classification{}, err
	}
	result.Resource = resource
	switch {
	case strings.Contains(desc, "Request-based billing"):
		result.BillingModel = billingRequestBased
	case strings.Contains(desc, "Instance-based billing"):
		result.BillingModel = billingInstanceBased
	default:
		return classification{}, fmt.Errorf("unknown billing model: %s", desc)
	}
	if result.BillingModel == billingRequestBased {
		if strings.Contains(desc, "Min Instance") {
			result.State = stateIdle
		} else {
			result.State = stateActive
		}
		_, tier, explicit := strings.Cut(desc, " Tier ")
		switch {
		case !explicit || tier == "1 (Request-based billing)":
			result.RegionTier = tierOne
		case tier == "2 (Request-based billing)":
			result.RegionTier = tierTwo
		default:
			return classification{}, fmt.Errorf("unknown region tier: %s", desc)
		}
	}

	return result, nil
}

func classifyInstance(desc string) (classification, error) {
	resource, err := classifyComputeResource(desc)
	if err != nil {
		return classification{}, err
	}
	return classification{
		Workload:     workloadInstance,
		Resource:     resource,
		BillingModel: billingInstanceBased,
	}, nil
}

func classifyWorkerPool(desc string) (classification, error) {
	resource, err := classifyComputeResource(desc)
	if err != nil {
		return classification{}, err
	}
	return classification{
		Workload:     workloadWorkerPool,
		Resource:     resource,
		BillingModel: billingInstanceBased,
	}, nil
}

func classifyGPU(desc string) (classification, error) {
	result := classification{Resource: resourceGPU, BillingModel: billingInstanceBased}
	model, tail, ok := strings.Cut(desc, " GPU with ")
	if !ok {
		return classification{}, fmt.Errorf("invalid GPU description: %s", desc)
	}
	switch model {
	case "NVIDIA L4":
		result.GPUModel = gpuNvidiaL4
	case "NVIDIA RTX Pro 6000":
		result.GPUModel = gpuNvidiaRTXPro6000
	default:
		return classification{}, fmt.Errorf("unknown GPU model: %s", model)
	}

	mode, _, _ := strings.Cut(tail, " in ")
	switch mode {
	case "zonal redundancy":
		result.Redundancy = redundancyZonal
	case "no zonal redundancy":
		result.Redundancy = redundancyNonZonal
	default:
		return classification{}, fmt.Errorf("unknown GPU redundancy: %s", mode)
	}
	return result, nil
}

func classifyCommitment(desc string) (classification, error) {
	// The catalog reports both fee families as Compute / OnDemand.
	// Keep them separate even when the region and term match.
	result := classification{
		Resource: resourceCommitment,
	}
	var region, term string
	if rest, ok := strings.CutPrefix(desc, "Cloud Run Committed Use Discounts - "); ok {
		result.CommitmentType = "committed_use_discount"
		region, term, _ = strings.Cut(rest, " - ")
	} else if rest, ok := strings.CutPrefix(desc, "Commitment - dollar based v1: Cloud Run "); ok {
		result.CommitmentType = "dollar_based_v1"
		region, term, _ = strings.Cut(rest, " for ")
	} else {
		return classification{}, fmt.Errorf("unknown commitment: %s", desc)
	}
	if region == "" || strings.Contains(region, " ") {
		return classification{}, fmt.Errorf("invalid commitment region: %s", desc)
	}
	switch term {
	case "1 Year", "1 year":
		result.CommitmentTerm = "1_year"
	case "3 Year", "3 years":
		result.CommitmentTerm = "3_years"
	default:
		return classification{}, fmt.Errorf("unknown commitment term: %s", desc)
	}
	return result, nil
}

func classifyComputeResource(desc string) (string, error) {
	switch {
	case strings.Contains(desc, " CPU "):
		return resourceCPU, nil
	case strings.Contains(desc, " Memory "):
		return resourceMemory, nil
	default:
		return "", fmt.Errorf("unknown compute resource: %s", desc)
	}
}
