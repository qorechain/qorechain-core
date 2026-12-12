package types

const (
	EventRollupCreated     = "rollup_created"
	EventRollupPaused      = "rollup_paused"
	EventRollupResumed     = "rollup_resumed"
	EventRollupStopped     = "rollup_stopped"
	EventBatchSubmitted    = "batch_submitted"
	EventBatchChallenged   = "batch_challenged"
	EventChallengeResolved = "challenge_resolved"
	EventBatchFinalized    = "batch_finalized"
	EventBatchRejected     = "batch_rejected"
	EventDABlobStored      = "da_blob_stored"
	EventDABlobPruned      = "da_blob_pruned"
	EventProfileSuggested  = "profile_suggested"
	// EventVerificationKeySet is emitted from v3.2.7 (FeatureRDKZKVerificationKey)
	// when a rollup's ZK verification key is set, at creation or later.
	EventVerificationKeySet = "rdk_verification_key_set"
	// v3.2.8 (FeatureRDKPostRollupData, FeatureRDKBasedSequencing).
	EventRollupDataPosted    = "rdk_data_posted"
	EventPostedDataPruned    = "rdk_posted_data_pruned"
	EventInboxConsumed       = "rdk_inbox_consumed"
	EventRollupSequencingSet = "rdk_sequencing_set"
)
