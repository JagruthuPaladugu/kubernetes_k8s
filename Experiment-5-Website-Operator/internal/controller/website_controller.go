package controller

import (
	"context"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	webv1alpha1 "klu.edu/website-operator/api/v1alpha1"
)

type WebsiteReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=web.klu.edu,resources=websites,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=web.klu.edu,resources=websites/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=web.klu.edu,resources=websites/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete

func (r *WebsiteReconciler) Reconcile(
	ctx context.Context,
	req ctrl.Request,
) (ctrl.Result, error) {

	log := logf.FromContext(ctx)

	// 1. Read Website resource
	var website webv1alpha1.Website

	if err := r.Get(ctx, req.NamespacedName, &website); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	replicas := int32(1)

	if website.Spec.Replicas != nil {
		replicas = *website.Spec.Replicas
	}

	labels := map[string]string{
		"app": website.Name,
	}

	// 2. Create or update Deployment
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      website.Name,
			Namespace: website.Namespace,
		},
	}

	_, err := controllerutil.CreateOrUpdate(
		ctx, r.Client, deployment, func() error {

			deployment.Spec.Replicas = &replicas

			deployment.Spec.Selector = &metav1.LabelSelector{
				MatchLabels: labels,
			}

			deployment.Spec.Template.ObjectMeta.Labels = labels

			deployment.Spec.Template.Spec.Containers = []corev1.Container{
				{
					Name:            "nginx",
					Image:           "nginx:alpine",
					ImagePullPolicy: corev1.PullIfNotPresent,

					Command: []string{"/bin/sh", "-c"},

					Args: []string{
						`printf '%s\n' "$MESSAGE" > /usr/share/nginx/html/index.html && exec nginx -g 'daemon off;'`,
					},

					Env: []corev1.EnvVar{
						{
							Name:  "MESSAGE",
							Value: website.Spec.Message,
						},
					},

					Ports: []corev1.ContainerPort{
						{
							ContainerPort: 80,
							Protocol:      corev1.ProtocolTCP,
						},
					},
				},
			}

			return controllerutil.SetControllerReference(
				&website, deployment, r.Scheme,
			)
		},
	)

	if err != nil {
		return ctrl.Result{}, err
	}

	// 3. Create or update Service
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      website.Name,
			Namespace: website.Namespace,
		},
	}

	_, err = controllerutil.CreateOrUpdate(
		ctx, r.Client, service, func() error {

			service.Spec.Selector = labels
			service.Spec.Type = corev1.ServiceTypeClusterIP

			service.Spec.Ports = []corev1.ServicePort{
				{
					Port:       80,
					TargetPort: intstr.FromInt(80),
					Protocol:   corev1.ProtocolTCP,
				},
			}

			return controllerutil.SetControllerReference(
				&website, service, r.Scheme,
			)
		},
	)

	if err != nil {
		return ctrl.Result{}, err
	}

	// 4. Update Website status
	oldWebsite := website.DeepCopy()

	website.Status.ReadyReplicas = deployment.Status.ReadyReplicas

	website.Status.URL = "http://" +
		service.Name + "." +
		service.Namespace + ".svc.cluster.local"

	condition := metav1.Condition{
		Type:               "Available",
		Status:             metav1.ConditionFalse,
		Reason:             "PodsNotReady",
		Message:            "Waiting for Pods to become available",
		ObservedGeneration: website.Generation,
	}

	if deployment.Status.ObservedGeneration == deployment.Generation &&
		deployment.Status.AvailableReplicas >= replicas &&
		deployment.Status.UpdatedReplicas == replicas {

		condition.Status = metav1.ConditionTrue
		condition.Reason = "PodsAvailable"
		condition.Message = "Website is available"
	}

	meta.SetStatusCondition(
		&website.Status.Conditions,
		condition,
	)

	if err := r.Status().Patch(
		ctx,
		&website,
		client.MergeFrom(oldWebsite),
	); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("Website reconciled",
		"name", website.Name,
		"replicas", replicas,
		"ready", website.Status.ReadyReplicas,
	)

	return ctrl.Result{}, nil
}

func (r *WebsiteReconciler) SetupWithManager(
	mgr ctrl.Manager,
) error {

	return ctrl.NewControllerManagedBy(mgr).
		For(&webv1alpha1.Website{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Named("website").
		Complete(r)
}
