package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orkestra/internal/api"
	"github.com/orkestra/internal/client"
	"github.com/orkestra/internal/policy"
	"github.com/orkestra/internal/propagation"
)

// defaultServer is the control plane address used when neither --server nor
// ORKESTRA_SERVER is set.
const defaultServer = "http://localhost:8080"

// newFlagSet creates a FlagSet with the shared --server flag registered.
func newFlagSet(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	server := os.Getenv("ORKESTRA_SERVER")
	if server == "" {
		server = defaultServer
	}
	addr := fs.String("server", server, "Orkestra server URL (env ORKESTRA_SERVER)")
	return fs, addr
}

// fail prints an error and exits with a non-zero status.
func fail(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "Error: "+format+"\n", args...)
	os.Exit(1)
}

// newTable returns a tabwriter for aligned column output.
func newTable() *tabwriter.Writer {
	return tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
}

// formatTime renders a timestamp for tables, or "-" if it was never set.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// parseLabels turns a "k=v,k2=v2" flag value into a label map. An empty
// value yields no labels, which clears them on `cluster label`.
func parseLabels(value string) (map[string]string, error) {
	labels := map[string]string{}
	for _, pair := range strings.Split(value, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		key, val, ok := strings.Cut(pair, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if !ok || key == "" {
			return nil, fmt.Errorf("label %q must be in key=value form", pair)
		}
		if _, dup := labels[key]; dup {
			return nil, fmt.Errorf("label key %q given more than once", key)
		}
		labels[key] = val
	}
	if len(labels) == 0 {
		return nil, nil
	}
	return labels, nil
}

// formatLabels renders labels for table output, sorted so the column is
// stable between runs.
func formatLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return "-"
	}
	pairs := make([]string, 0, len(labels))
	for k, v := range labels {
		pairs = append(pairs, k+"="+v)
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

func handleClusterCommand(args []string) {
	if len(args) == 0 {
		printClusterUsage()
		return
	}

	switch args[0] {
	case "register":
		fs, server := newFlagSet("cluster register")
		name := fs.String("name", "", "Cluster name (required)")
		kubeconfig := fs.String("kubeconfig", "", "Path to kubeconfig (required)")
		labelFlag := fs.String("labels", "", "Comma-separated key=value cluster labels, used by policies")
		fs.Parse(args[1:])

		if *name == "" || *kubeconfig == "" {
			fmt.Fprintln(os.Stderr, "Error: --name and --kubeconfig are required")
			fs.Usage()
			os.Exit(1)
		}

		labels, err := parseLabels(*labelFlag)
		if err != nil {
			fail("invalid --labels: %v", err)
		}

		// The server opens the kubeconfig itself, so send an absolute path
		// rather than one relative to this shell's working directory.
		path, err := filepath.Abs(*kubeconfig)
		if err != nil {
			fail("invalid kubeconfig path: %v", err)
		}

		cluster, err := client.New(*server).RegisterCluster(*name, path, labels)
		if err != nil {
			fail("registering cluster: %v", err)
		}
		fmt.Printf("✅ Cluster '%s' registered successfully (endpoint: %s)\n", cluster.Name, cluster.Endpoint)
		if len(cluster.Labels) > 0 {
			fmt.Printf("   labels: %s\n", formatLabels(cluster.Labels))
		}

	case "label":
		fs, server := newFlagSet("cluster label")
		labelFlag := fs.String("labels", "", "Comma-separated key=value labels; empty clears all labels")
		name := nameFromArgs(fs, args[1:])
		if name == "" {
			fmt.Fprintln(os.Stderr, "Error: cluster name is required")
			fmt.Fprintln(os.Stderr, "Usage: orkestra cluster label <name> --labels key=value[,key=value]")
			os.Exit(1)
		}

		labels, err := parseLabels(*labelFlag)
		if err != nil {
			fail("invalid --labels: %v", err)
		}

		cluster, err := client.New(*server).SetClusterLabels(name, labels)
		if err != nil {
			fail("setting cluster labels: %v", err)
		}
		fmt.Printf("✅ Cluster '%s' labels: %s\n", cluster.Name, formatLabels(cluster.Labels))

	case "list":
		fs, server := newFlagSet("cluster list")
		fs.Parse(args[1:])

		clusters, err := client.New(*server).ListClusters()
		if err != nil {
			fail("listing clusters: %v", err)
		}
		if len(clusters) == 0 {
			fmt.Println("No clusters registered.")
			return
		}

		tw := newTable()
		fmt.Fprintln(tw, "NAME\tSTATUS\tNODES\tLABELS\tENDPOINT\tLAST CHECK")
		for _, c := range clusters {
			fmt.Fprintf(tw, "%s\t%s\t%d/%d\t%s\t%s\t%s\n",
				c.Name, c.Status, c.ReadyNodes, c.NodeCount, formatLabels(c.Labels), c.Endpoint, formatTime(c.LastHealthCheck))
		}
		tw.Flush()

	default:
		fmt.Fprintf(os.Stderr, "Unknown cluster subcommand: %s\n\n", args[0])
		printClusterUsage()
		os.Exit(1)
	}
}

func printClusterUsage() {
	fmt.Println(`Usage: orkestra cluster <subcommand>

Subcommands:
  register    Register a Kubernetes cluster
  list        List registered clusters and their health
  label       Replace a cluster's labels`)
}

// nameFromArgs pulls a positional name from the front of args, so both
// `<cmd> web --flag x` and `<cmd> --flag x web` work.
func nameFromArgs(fs *flag.FlagSet, args []string) string {
	var name string
	rest := args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		name, rest = rest[0], rest[1:]
	}
	fs.Parse(rest)
	if name == "" {
		name = fs.Arg(0)
	}
	return name
}

func handlePolicyCommand(args []string) {
	if len(args) == 0 {
		printPolicyUsage()
		return
	}

	switch args[0] {
	case "create":
		fs, server := newFlagSet("policy create")
		name := fs.String("name", "", "Policy name (required)")
		match := fs.String("match", "", "Comma-separated key=value cluster labels to select on")
		count := fs.Int("count", 0, "How many clusters to place on (0 = every matching cluster)")
		spreadBy := fs.String("spread-by", "", "Label to spread across: at most one cluster per value")
		description := fs.String("description", "", "What this policy is for")
		replace := fs.Bool("replace", false, "Replace the policy if it already exists")
		fs.Parse(args[1:])

		if *name == "" {
			fmt.Fprintln(os.Stderr, "Error: --name is required")
			fs.Usage()
			os.Exit(1)
		}

		selector, err := parseLabels(*match)
		if err != nil {
			fail("invalid --match: %v", err)
		}

		p := &policy.Policy{
			Name:          *name,
			Description:   *description,
			MatchLabels:   selector,
			ClusterCount:  *count,
			SpreadByLabel: *spreadBy,
		}

		c := client.New(*server)
		stored, err := c.CreatePolicy(p)
		if *replace {
			stored, err = c.PutPolicy(p)
		}
		if err != nil {
			fail("creating policy: %v", err)
		}
		fmt.Printf("✅ Policy '%s' stored (%s)\n", stored.Name, describePolicy(stored))

	case "list":
		fs, server := newFlagSet("policy list")
		fs.Parse(args[1:])

		policies, err := client.New(*server).ListPolicies()
		if err != nil {
			fail("listing policies: %v", err)
		}
		if len(policies) == 0 {
			fmt.Println("No policies defined.")
			return
		}

		tw := newTable()
		fmt.Fprintln(tw, "NAME\tSELECTOR\tCLUSTERS\tSPREAD BY\tCREATED")
		for _, p := range policies {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				p.Name, formatLabels(p.MatchLabels), formatCount(p.ClusterCount),
				orDash(p.SpreadByLabel), formatTime(p.CreatedAt))
		}
		tw.Flush()

	case "show":
		fs, server := newFlagSet("policy show")
		name := nameFromArgs(fs, args[1:])
		if name == "" {
			fmt.Fprintln(os.Stderr, "Error: policy name is required")
			fmt.Fprintln(os.Stderr, "Usage: orkestra policy show <name>")
			os.Exit(1)
		}

		c := client.New(*server)
		p, err := c.GetPolicy(name)
		if err != nil {
			fail("getting policy: %v", err)
		}
		decision, err := c.PolicyPlacement(name)
		if err != nil {
			fail("getting policy placement: %v", err)
		}

		fmt.Printf("Policy %s\n", p.Name)
		if p.Description != "" {
			fmt.Printf("  description:  %s\n", p.Description)
		}
		fmt.Printf("  selector:     %s\n", formatLabels(p.MatchLabels))
		fmt.Printf("  clusters:     %s\n", formatCount(p.ClusterCount))
		fmt.Printf("  spread by:    %s\n", orDash(p.SpreadByLabel))
		fmt.Printf("\nWould place on: %s\n", orDash(strings.Join(decision.Clusters, ", ")))
		if decision.Warning != "" {
			fmt.Printf("⚠️  %s\n", decision.Warning)
		}

		fmt.Println()
		tw := newTable()
		fmt.Fprintln(tw, "CLUSTER\tCHOSEN\tSTATUS\tNODES\tCPU\tMEMORY\tREASON")
		for _, c := range decision.Candidates {
			chosen := ""
			if c.Selected {
				chosen = "✅"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\n",
				c.Cluster, chosen, c.Status, c.ReadyNodes,
				formatCPU(c.AllocatableCPUMilli), formatMemory(c.AllocatableMemoryBytes), c.Reason)
		}
		tw.Flush()

	case "delete":
		fs, server := newFlagSet("policy delete")
		name := nameFromArgs(fs, args[1:])
		if name == "" {
			fmt.Fprintln(os.Stderr, "Error: policy name is required")
			fmt.Fprintln(os.Stderr, "Usage: orkestra policy delete <name>")
			os.Exit(1)
		}

		if err := client.New(*server).DeletePolicy(name); err != nil {
			fail("deleting policy: %v", err)
		}
		fmt.Printf("✅ Policy '%s' deleted\n", name)

	default:
		fmt.Fprintf(os.Stderr, "Unknown policy subcommand: %s\n\n", args[0])
		printPolicyUsage()
		os.Exit(1)
	}
}

func printPolicyUsage() {
	fmt.Println(`Usage: orkestra policy <subcommand>

Subcommands:
  create      Define a propagation policy
  list        List propagation policies
  show        Show a policy and the clusters it would choose right now
  delete      Delete a propagation policy`)
}

// describePolicy summarises a policy on one line.
func describePolicy(p *policy.Policy) string {
	clusters := formatCount(p.ClusterCount) + " clusters"
	if p.ClusterCount == 1 {
		clusters = "1 cluster"
	}
	parts := []string{"selector " + formatLabels(p.MatchLabels), clusters}
	if p.SpreadByLabel != "" {
		parts = append(parts, "spread by "+p.SpreadByLabel)
	}
	return strings.Join(parts, ", ")
}

// formatCount renders a policy's cluster count, where zero means all.
func formatCount(count int) string {
	if count == 0 {
		return "all matching"
	}
	return fmt.Sprintf("%d", count)
}

// formatCPU renders millicores as cores.
func formatCPU(milli int64) string {
	if milli == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f", float64(milli)/1000)
}

// formatMemory renders bytes as GiB.
func formatMemory(bytes int64) string {
	if bytes == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1fGi", float64(bytes)/float64(1<<30))
}

// orDash renders an empty string as "-".
func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func handleDeployCommand(args []string) {
	fs, server := newFlagSet("deploy")
	file := fs.String("file", "", "Deployment manifest file (required)")
	clusters := fs.String("clusters", "", "Comma-separated cluster names")
	policyName := fs.String("policy", "", "Propagation policy that chooses the clusters")
	fs.Parse(args)

	if *file == "" {
		fmt.Fprintln(os.Stderr, "Error: --file is required")
		fs.Usage()
		os.Exit(1)
	}
	if (*clusters == "") == (*policyName == "") {
		fmt.Fprintln(os.Stderr, "Error: give either --clusters or --policy")
		fs.Usage()
		os.Exit(1)
	}

	manifest, err := os.ReadFile(*file)
	if err != nil {
		fail("reading manifest: %v", err)
	}

	c := client.New(*server)

	var resp *api.PropagateResponse
	if *policyName != "" {
		resp, err = c.PropagateByPolicy(string(manifest), *policyName)
	} else {
		var targets []string
		for _, name := range strings.Split(*clusters, ",") {
			if name = strings.TrimSpace(name); name != "" {
				targets = append(targets, name)
			}
		}
		resp, err = c.Propagate(string(manifest), targets)
	}
	if err != nil {
		fail("propagating deployment: %v", err)
	}

	if resp.Policy != "" {
		fmt.Printf("Policy %s chose: %s\n", resp.Policy, strings.Join(resp.Placement.Clusters, ", "))
		if resp.Placement.Warning != "" {
			fmt.Printf("⚠️  %s\n", resp.Placement.Warning)
		}
	}

	fmt.Printf("Deployment %s/%s:\n", resp.Namespace, resp.Name)
	failed := 0
	tw := newTable()
	for _, r := range resp.Results {
		if r.Action == propagation.ActionFailed {
			failed++
			fmt.Fprintf(tw, "  ❌ %s\t%s\t%s\n", r.Cluster, r.Action, r.Error)
		} else {
			fmt.Fprintf(tw, "  ✅ %s\t%s\t\n", r.Cluster, r.Action)
		}
	}
	tw.Flush()

	if failed > 0 {
		fail("%d of %d clusters failed", failed, len(resp.Results))
	}
}

func handleDeploymentCommand(args []string) {
	if len(args) == 0 {
		printDeploymentUsage()
		return
	}

	switch args[0] {
	case "list":
		fs, server := newFlagSet("deployment list")
		fs.Parse(args[1:])

		records, err := client.New(*server).ListDeployments()
		if err != nil {
			fail("listing deployments: %v", err)
		}
		if len(records) == 0 {
			fmt.Println("No deployments propagated.")
			return
		}

		tw := newTable()
		fmt.Fprintln(tw, "NAMESPACE\tNAME\tCLUSTERS\tPOLICY\tPROPAGATED")
		for _, r := range records {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				r.Namespace, r.Name, strings.Join(r.Clusters, ","), orDash(r.Policy), formatTime(r.PropagatedAt))
		}
		tw.Flush()

	case "status":
		fs, server := newFlagSet("deployment status")
		namespace := fs.String("namespace", "default", "Deployment namespace")
		// Accept the name before or after flags: `status web -namespace x`
		// and `status -namespace x web` both work.
		name := nameFromArgs(fs, args[1:])
		if name == "" {
			fmt.Fprintln(os.Stderr, "Error: deployment name is required")
			fmt.Fprintln(os.Stderr, "Usage: orkestra deployment status <name> [--namespace <ns>]")
			os.Exit(1)
		}

		status, err := client.New(*server).DeploymentStatus(*namespace, name)
		if err != nil {
			fail("getting deployment status: %v", err)
		}

		overall := "Progressing"
		if status.Ready {
			overall = "Ready"
		}
		fmt.Printf("Deployment %s/%s: %s\n", status.Namespace, status.Name, overall)
		if status.Policy != "" {
			fmt.Printf("Placed by policy %s\n", status.Policy)
		}
		fmt.Println()

		tw := newTable()
		fmt.Fprintln(tw, "CLUSTER\tREADY\tUP-TO-DATE\tAVAILABLE\tSTATUS")
		for _, s := range status.Statuses {
			state := "Progressing"
			switch {
			case s.Error != "":
				state = "Error: " + s.Error
			case s.Ready:
				state = "Ready"
			}
			fmt.Fprintf(tw, "%s\t%d/%d\t%d\t%d\t%s\n",
				s.Cluster, s.ReadyReplicas, s.DesiredReplicas, s.UpdatedReplicas, s.AvailableReplicas, state)
		}
		tw.Flush()

		if len(status.Failovers) > 0 {
			fmt.Println("\nFailovers:")
			for _, f := range status.Failovers {
				line := fmt.Sprintf("  %s  %s -> %s (%s)", formatTime(f.At), f.From, f.To, f.Reason)
				if f.Policy != "" {
					line += fmt.Sprintf(" [rescheduled by policy %s]", f.Policy)
				}
				fmt.Println(line)
				if f.CleanupError != "" {
					fmt.Printf("    ⚠️  could not remove from %s: %s\n", f.From, f.CleanupError)
				}
			}
		}

	default:
		fmt.Fprintf(os.Stderr, "Unknown deployment subcommand: %s\n\n", args[0])
		printDeploymentUsage()
		os.Exit(1)
	}
}

func printDeploymentUsage() {
	fmt.Println(`Usage: orkestra deployment <subcommand>

Subcommands:
  list                     List propagated deployments
  status <name>            Show live rollout status on each cluster`)
}

func printUsage() {
	fmt.Println(`Usage: orkestra <command> [options]

Commands:
  serve                    Start the control plane server (default)
  cluster register         Register a Kubernetes cluster
  cluster list             List registered clusters and their health
  cluster label <name>     Replace a cluster's labels
  policy create            Define a propagation policy
  policy list              List propagation policies
  policy show <name>       Show a policy and the clusters it would choose
  policy delete <name>     Delete a propagation policy
  deploy                   Propagate a deployment to member clusters
  deployment list          List propagated deployments
  deployment status <name> Show live rollout status on each cluster

Server Options:
  --config <path>          Path to config file (default: config.yaml)

Client Options (all commands except serve):
  --server <url>           Orkestra server URL (default: http://localhost:8080,
                           or env ORKESTRA_SERVER)

Cluster Register Options:
  --name <name>            Cluster name (required)
  --kubeconfig <path>      Path to kubeconfig (required)
  --labels <list>          Comma-separated key=value labels (optional)

Cluster Label Options:
  --labels <list>          Comma-separated key=value labels; empty clears them

Policy Create Options:
  --name <name>            Policy name (required)
  --match <list>           Comma-separated key=value cluster labels to select on
  --count <n>              How many clusters to place on (0 = all matching)
  --spread-by <label>      Label to spread across: one cluster per value
  --description <text>     What this policy is for
  --replace                Replace the policy if it already exists

Deploy Options:
  --file <path>            Deployment manifest file (required)
  --clusters <list>        Comma-separated cluster names (or use --policy)
  --policy <name>          Propagation policy that chooses the clusters

Deployment Status Options:
  --namespace <ns>         Deployment namespace (default: default)`)
}
