// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// adminDeclarations answers the findings of lot L10 of issue 1599, on the
// routes the actions of the instance administration packages reach:
// sidekiq, billingadmin, planlimits, dbmigrations, usagedata, features, geo,
// systemhooks, the two applications packages, experiments, activecontext,
// datamanagement, organizations, namespaces, projectstoragemoves,
// projecttemplates and topics. paramDeclarations appends it after its own
// rows, in the order lotDeclarations names the lots.
func adminDeclarations() []paramDeclaration {
	return nil
}
