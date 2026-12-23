package provider

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/apierror"
	"github.com/Prideth/terraform-provider-sap-integration-suite/internal/client/cloudintegration"
)

// Poll timing for deployments; variables so that tests can shorten them.
var (
	deploymentPollInterval = 3 * time.Second
	deploymentPollMax      = 20 * time.Second
)

// runtimeView reads the deployments of one runtime: the Cloud Integration
// runtime under /api/v1 (or an Edge Integration Cell's location root), or the
// Integration Cell under /location/integrationcell/api/v1.
type runtimeView struct {
	client *cloudintegration.Client
	// listOnly reads a deployment through the list: under the Integration
	// Cell's location root the single entity answered 404 even while the
	// list showed the deployment STARTED (tenant, 2026-11-14).
	listOnly bool
}

func cloudRuntime(client *cloudintegration.Client) runtimeView {
	return runtimeView{client: client}
}

// integrationCellRuntime is the Integration Cell of the tenant client
// addresses. Its deployments are known only from tenant probes (.specs
// PENDING #80); SAP documents the location root only for Edge Integration
// Cells.
func integrationCellRuntime(client *cloudintegration.Client) (runtimeView, error) {
	ic, err := client.AtLocation(cloudintegration.IntegrationCellLocation)
	if err != nil {
		return runtimeView{}, err
	}
	return runtimeView{client: ic, listOnly: true}, nil
}

func (v runtimeView) get(ctx context.Context, id string) (*cloudintegration.RuntimeArtifact, error) {
	if v.listOnly {
		return v.client.FindRuntimeArtifact(ctx, id)
	}
	return v.client.GetRuntimeArtifact(ctx, id)
}

// deploymentWait describes one wait for a deployment.
type deploymentWait struct {
	// tasks reads BuildAndDeployStatus; it is the client the deploy went to.
	tasks *cloudintegration.Client
	// view is where the deployment is expected.
	view runtimeView
	// fallback is where it may have gone instead when the task succeeded but
	// view never lists it; nil means nowhere else is looked at.
	fallback *runtimeView
	// missingPolls is how many polls after a successful task may still miss
	// the deployment before elsewhere ends the wait.
	missingPolls int
	elsewhere    func(id, taskID string) error
}

// waitForRuntimeArtifact polls the shared runtime-artifacts entity for id
// until it reaches STARTED (success) or ERROR (failure), using exponential
// backoff with full jitter, bounded by ctx's deadline. It never sleeps a
// fixed duration. Shared by every *_deployment resource (integration flow,
// value mapping, ...) since they all deploy through the same runtime status
// model.
func waitForRuntimeArtifact(ctx context.Context, client *cloudintegration.Client, id string) (*cloudintegration.RuntimeArtifact, error) {
	return waitForDeployment(ctx, client, id, "")
}

// waitForDeployment is waitForRuntimeArtifact that also follows the task a
// deploy request returned (empty: no task). While the runtime artifact does
// not exist yet, it reads the task in BuildAndDeployStatus: a failed task
// ends the wait at once, and a task that succeeded while the artifact still
// does not appear means SAP deployed it to another runtime (see
// deployedElsewhere), so waiting for the timeout would be pointless.
func waitForDeployment(ctx context.Context, client *cloudintegration.Client, id, taskID string) (*cloudintegration.RuntimeArtifact, error) {
	artifact, _, err := deploymentWait{
		tasks:        client,
		view:         cloudRuntime(client),
		missingPolls: missingPollsAfterSuccess,
		elsewhere:    deployedElsewhere,
	}.run(ctx, id, taskID)
	return artifact, err
}

// run polls until the deployment is STARTED or ERROR and returns the runtime
// it was found in.
func (w deploymentWait) run(ctx context.Context, id, taskID string) (*cloudintegration.RuntimeArtifact, runtimeView, error) {
	view, switched := w.view, false
	attempt, missingAfterSuccess, limit := 0, 0, w.missingPolls
	for {
		artifact, err := view.get(ctx, id)
		if err == nil {
			switch artifact.Status {
			case cloudintegration.StatusStarted:
				return artifact, view, nil
			case cloudintegration.StatusError:
				return nil, view, deploymentFailure(ctx, view, id)
			}
		} else {
			var apiErr *apierror.Error
			if !errors.As(err, &apiErr) || !apiErr.IsNotFound() {
				return nil, view, err
			}
			// Not found yet: the runtime artifact has not been created by
			// SAP's asynchronous deployment pipeline. Keep polling, unless the
			// deploy task says there is nothing to wait for.
			missing, err := checkDeployTask(ctx, w.tasks, id, taskID, &missingAfterSuccess, limit)
			if err != nil {
				return nil, view, err
			}
			if missing {
				if w.fallback == nil || switched {
					return nil, view, w.elsewhere(id, taskID)
				}
				// The task succeeded somewhere else: follow it there.
				view, switched, missingAfterSuccess, limit = *w.fallback, true, 0, missingPollsOnIntegrationCell
				continue
			}
		}

		delay := pollBackoff(attempt)
		attempt++

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, view, fmt.Errorf("timed out waiting for the deployment to become ready: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

// waitForUndeploy polls until view no longer lists id. On the Integration
// Cell an undeploy is asynchronous: a deployment showed STOPPING minutes
// after its DELETE was accepted (tenant, 2026-11-14).
func waitForUndeploy(ctx context.Context, view runtimeView, id string) error {
	for attempt := 0; ; attempt++ {
		_, err := view.get(ctx, id)
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		timer := time.NewTimer(pollBackoff(attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("timed out waiting for %s to be undeployed: %w", id, ctx.Err())
		case <-timer.C:
		}
	}
}

// deploymentFailure builds the error for a deployment SAP reports as ERROR.
// The reason is a separate media entity; reading it is best effort, since
// the deployment failed either way.
func deploymentFailure(ctx context.Context, view runtimeView, id string) error {
	errInfo, err := view.client.GetRuntimeArtifactErrorInformation(ctx, id)
	if err != nil || errInfo == "" {
		errInfo = "SAP reported status ERROR without further detail on the runtime artifact"
	}
	return fmt.Errorf("deployment failed: %s", errInfo)
}

// pollBackoff computes an exponential backoff with full jitter for status
// polling, capped at deploymentPollMax.
func pollBackoff(attempt int) time.Duration {
	capped := math.Min(float64(deploymentPollMax), float64(deploymentPollInterval)*math.Pow(1.5, float64(attempt)))
	//nolint:gosec // G404: jitter timing does not need a cryptographically secure random source
	return time.Duration(rand.Int63n(int64(capped))) + deploymentPollInterval/2
}

// missingPollsAfterSuccess is how many polls in a row may still find no
// runtime artifact after SAP reported the deploy task as SUCCESS. On a
// tenant, a flow deployed to the Cloud Integration runtime was STARTED on
// the first poll after SUCCESS.
const missingPollsAfterSuccess = 3

// checkDeployTask reads the deploy task while the runtime artifact is still
// missing. It returns an error when the task failed, and missing = true when
// the task succeeded and the artifact has not appeared for maxMissing polls.
// A failing status read is ignored: the runtime status stays the source of
// truth and the timeout still applies.
func checkDeployTask(ctx context.Context, client *cloudintegration.Client, id, taskID string, missingAfterSuccess *int, maxMissing int) (missing bool, err error) {
	if taskID == "" {
		return false, nil
	}
	task, err := client.GetBuildAndDeployStatus(ctx, taskID)
	if err != nil {
		return false, nil //nolint:nilerr // best effort; the runtime status and the timeout still decide
	}
	status := strings.ToUpper(task.Status)
	switch {
	case status == "SUCCESS":
		*missingAfterSuccess++
		return *missingAfterSuccess >= maxMissing, nil
	case strings.Contains(status, "FAIL") || strings.Contains(status, "ERROR"):
		return false, fmt.Errorf("deployment failed: SAP reports the deployment task %s of %s as %s", taskID, id, task.Status)
	}
	return false, nil
}

// deployedElsewhere explains the case a tenant showed in September 2026: a
// flow whose externalized parameter SAP_ProfileId is "integrationcell" is
// deployed successfully, but to the Integration Cell runtime, so it never
// appears among the Cloud Integration runtime artifacts. With
// SAP_ProfileId "iflmap" the same flow was STARTED at once. A probe of
// 2026-11-14 found such a flow still STARTED on the Integration Cell weeks
// later, so the message says that it keeps running.
func deployedElsewhere(id, taskID string) error {
	return fmt.Errorf("SAP reports the deployment task %s as SUCCESS, but %s does not appear in the Cloud "+
		"Integration runtime. It was most likely deployed to another runtime profile: check the flow's "+
		"SAP_ProfileId configuration parameter. \"integrationcell\" deploys to the Integration Cell, where the "+
		"flow now runs. Without enable_unofficial = true this provider cannot see or undeploy it there: undeploy "+
		"it under Monitor > Integrations and APIs with the Integration Cell runtime selected, or set "+
		"enable_unofficial = true to have this resource track it. To deploy to Cloud Integration instead, set "+
		"SAP_ProfileId to \"iflmap\" with sapintegrationsuite_integration_flow_configuration", taskID, id)
}

// integrationCellMissing ends the wait for an API artifact deployment whose
// task succeeded while the Integration Cell does not list it.
func integrationCellMissing(id, taskID string) error {
	return fmt.Errorf("SAP reports the deployment task %s as SUCCESS, but %s does not appear among the "+
		"Integration Cell's runtime artifacts", taskID, id)
}

// missingPollsOnIntegrationCell is missingPollsAfterSuccess for the
// Integration Cell. A probe saw an API artifact STARTED about ten seconds
// after its task reported SUCCESS (2026-11-14), so a few more polls are
// allowed there.
const missingPollsOnIntegrationCell = 8

// unconfirmedDeployment stands in for the runtime artifact when SAP accepted
// a deploy request but the wait for STARTED failed (timeout, ERROR, a task
// that went elsewhere). A deployment may exist or still come up; on a tenant
// in September 2026 a value mapping was still STARTING after five minutes and
// STARTED later. Create records it anyway: Terraform then marks the resource
// tainted, and the next apply or destroy undeploys it instead of leaving it
// running untracked. The status comes from one last read with a fresh time
// limit, since ctx may already have expired; the version is the planned one,
// so the state matches the plan.
func unconfirmedDeployment(ctx context.Context, client *cloudintegration.Client, id, version string) *cloudintegration.RuntimeArtifact {
	return unconfirmedDeploymentIn(ctx, cloudRuntime(client), id, version)
}

// unconfirmedDeploymentIn is unconfirmedDeployment for a given runtime.
func unconfirmedDeploymentIn(ctx context.Context, view runtimeView, id, version string) *cloudintegration.RuntimeArtifact {
	status := "UNKNOWN"
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if artifact, err := view.get(readCtx, id); err == nil && artifact.Status != "" {
		status = artifact.Status
	}
	return &cloudintegration.RuntimeArtifact{ID: id, Version: version, Status: status}
}

// deploymentTaintedNote tells the user why the resource shows up tainted
// after a failed deployment.
const deploymentTaintedNote = "\n\nSAP accepted the deploy request, so the deployment is kept in state and marked " +
	"tainted: the next apply redeploys it and destroy undeploys it. Deployments of message mappings " +
	"and value mappings can take several minutes; raise timeouts.create if this was a timeout."
