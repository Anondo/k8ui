package usecase

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	v1 "k8s.io/api/core/v1"
)

// Namespace ...
type Namespace struct {
	k8sSvc service.K8sService
}

// NewNamespace ...
func NewNamespace(ksvc service.K8sService) domain.ResourceUsecase {
	return &Namespace{
		k8sSvc: ksvc,
	}
}

// List ...
func (n *Namespace) List(ctx context.Context) ([]domain.Resource, error) {

	nss, err := n.k8sSvc.Namespaces(ctx)
	if err != nil {
		return nil, err
	}

	resources := []domain.Resource{}

	for _, nss := range nss {
		resources = append(resources, domain.Resource{
			Name: nss.Name,
		})
	}

	return resources, nil
}

// Describe ...
func (n *Namespace) Describe(ctx context.Context, nsName string) (*string, error) {

	nsDesc, err := n.k8sSvc.DescribeNamespace(ctx, nsName)
	if err != nil {
		return nil, err
	}

	description := n.printNamespaceDescribe(nsDesc)

	return &description, nil
}

func (n *Namespace) printNamespaceDescribe(d *service.NamespaceDescribe) string {
	var b strings.Builder

	ns := d.Namespace

	fmt.Fprintf(&b, "Name:\t%s\n", ns.Name)

	fmt.Fprintf(&b, "Labels:\t")
	n.printNsMapIndented(ns.Labels, &b)

	fmt.Fprintf(&b, "Annotations:\t")
	if len(ns.Annotations) == 0 {
		fmt.Fprintf(&b, "<none>\n")
	} else {
		n.printNsMapIndented(ns.Annotations, &b)
	}

	fmt.Fprintf(&b, "Status:\t%s\n", ns.Status.Phase)
	fmt.Fprintln(&b)

	n.printNsResourceQuotas(d.ResourceQuotas, &b)

	n.printNsLimitRanges(d.LimitRanges, &b)

	return b.String()
}

// --- helpers ---

func (n *Namespace) printNsMapIndented(m map[string]string, b *strings.Builder) {
	if len(m) == 0 {
		fmt.Fprintf(b, "<none>\n")
		return
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	first := true
	for _, k := range keys {
		if first {
			fmt.Fprintf(b, "%s=%s\n", k, m[k])
			first = false
		} else {
			fmt.Fprintf(b, "\t%s=%s\n", k, m[k])
		}
	}
}

func (n *Namespace) printNsResourceQuotas(rqs []v1.ResourceQuota, b *strings.Builder) {
	if len(rqs) == 0 {
		fmt.Fprintln(b, "No resource quota.")
		fmt.Fprintln(b)
		return
	}

	fmt.Fprintln(b, "Resource Quotas:")
	for _, rq := range rqs {
		fmt.Fprintf(b, "  Name: %s\n", rq.Name)
		fmt.Fprintln(b, "  Hard:")
		n.printNsResourceListIndented(rq.Status.Hard, "    ", b)
		fmt.Fprintln(b, "  Used:")
		n.printNsResourceListIndented(rq.Status.Used, "    ", b)
		fmt.Fprintln(b)
	}
}

func (n *Namespace) printNsResourceListIndented(rl v1.ResourceList, indent string, b *strings.Builder) {
	keys := make([]string, 0, len(rl))
	for k := range rl {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)

	for _, k := range keys {
		rn := v1.ResourceName(k)
		qty := rl[rn]
		fmt.Fprintf(b, "%s%s:\t%s\n", indent, k, qty.String())
	}
}

func (n *Namespace) printNsLimitRanges(lrs []v1.LimitRange, b *strings.Builder) {
	fmt.Fprintln(b, "Resource Limits")

	fmt.Fprintln(b, " Type       Resource  Min  Max  Default Request  Default Limit  Max Limit/Request Ratio")
	fmt.Fprintln(b, " ----       --------  ---  ---  ---------------  -------------  -----------------------")

	if len(lrs) == 0 {
		return
	}

	for _, lr := range lrs {
		for _, item := range lr.Spec.Limits {

			resources := make(map[v1.ResourceName]struct{})
			for r := range item.Min {
				resources[r] = struct{}{}
			}
			for r := range item.Max {
				resources[r] = struct{}{}
			}
			for r := range item.Default {
				resources[r] = struct{}{}
			}
			for r := range item.DefaultRequest {
				resources[r] = struct{}{}
			}
			for r := range item.MaxLimitRequestRatio {
				resources[r] = struct{}{}
			}

			var resNames []string
			for r := range resources {
				resNames = append(resNames, string(r))
			}
			sort.Strings(resNames)

			for _, rnStr := range resNames {
				rn := v1.ResourceName(rnStr)

				min := "-"
				if q, ok := item.Min[rn]; ok && !q.IsZero() {
					min = q.String()
				}

				max := "-"
				if q, ok := item.Max[rn]; ok && !q.IsZero() {
					max = q.String()
				}

				defReq := "-"
				if q, ok := item.DefaultRequest[rn]; ok && !q.IsZero() {
					defReq = q.String()
				}

				defLim := "-"
				if q, ok := item.Default[rn]; ok && !q.IsZero() {
					defLim = q.String()
				}

				ratio := "-"
				if q, ok := item.MaxLimitRequestRatio[rn]; ok && !q.IsZero() {
					ratio = q.String()
				}

				fmt.Fprintf(b, " %-10s %-8s %-3s %-3s %-15s %-13s %-s\n",
					item.Type,
					rnStr,
					min,
					max,
					defReq,
					defLim,
					ratio,
				)
			}
		}
	}
}
