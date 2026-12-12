package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
)

// RegisterInterfaces registers the module's interface types.
func RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	registry.RegisterImplementations((*sdk.Msg)(nil),
		&MsgRegisterPQCKey{},
		&MsgRegisterPQCKeyV2{},
		&MsgMigratePQCKey{},
		&MsgRotatePQCKey{},
		&MsgAddAlgorithm{},
		&MsgDeprecateAlgorithm{},
		&MsgDisableAlgorithm{},
		// EVM-lane authorisation window. Without these two registrations the tx
		// decoder rejects the messages with "unable to resolve type URL", and the
		// unit tests never notice because they call the handlers directly.
		&MsgOpenEVMWindow{},
		&MsgCloseEVMWindow{},
		// EIP-7702 delegation consent and direct clear (v3.2.2).
		&MsgAuthorizeEVMDelegation{},
		&MsgClearEVMDelegation{},
		// Native KEM key registry (v3.2.5).
		&MsgRegisterKEMKey{},
		&MsgRemoveKEMKey{},
		// Post-quantum multisig registry (v3.2.7).
		&MsgRegisterPQCMultisig{},
		// EVM execution limits, governance only (v3.2.8).
		&MsgUpdateEVMLimits{},
		// SVM-lane authorisation window (v3.2.9).
		&MsgOpenSVMWindow{},
		&MsgCloseSVMWindow{},
	)

	// PQCHybridSignature is a TX extension option carried in
	// TxBody.extension_options under HybridSigTypeURL
	// ("/qorechain.pqc.v1.PQCHybridSignature"). It MUST be registered as a
	// TxExtensionOptionI implementation, otherwise the SDK tx decoder rejects
	// every PQC-signed tx with "unable to resolve type URL". The Any payload is
	// the proto-marshaled signature (see hybrid_proto.go); the ante handler
	// proto-decodes it.
	registry.RegisterImplementations((*txtypes.TxExtensionOptionI)(nil),
		&PQCHybridSignature{},
		// k-of-n member signatures of a multisig account (v3.2.7), under
		// MultisigSigTypeURL. Accepted by the ante only from FeaturePQCMultisig.
		&PQCMultisigSignature{},
	)
}

// RegisterLegacyAminoCodec registers the module's types on the amino codec.
func RegisterLegacyAminoCodec(cdc *codec.LegacyAmino) {
	cdc.RegisterConcrete(&MsgRegisterPQCKey{}, "pqc/MsgRegisterPQCKey", nil)
	cdc.RegisterConcrete(&MsgRegisterPQCKeyV2{}, "pqc/MsgRegisterPQCKeyV2", nil)
	cdc.RegisterConcrete(&MsgMigratePQCKey{}, "pqc/MsgMigratePQCKey", nil)
	cdc.RegisterConcrete(&MsgRotatePQCKey{}, "pqc/MsgRotatePQCKey", nil)
	cdc.RegisterConcrete(&MsgAddAlgorithm{}, "pqc/MsgAddAlgorithm", nil)
	cdc.RegisterConcrete(&MsgDeprecateAlgorithm{}, "pqc/MsgDeprecateAlgorithm", nil)
	cdc.RegisterConcrete(&MsgDisableAlgorithm{}, "pqc/MsgDisableAlgorithm", nil)
	cdc.RegisterConcrete(&MsgOpenEVMWindow{}, "pqc/MsgOpenEVMWindow", nil)
	cdc.RegisterConcrete(&MsgCloseEVMWindow{}, "pqc/MsgCloseEVMWindow", nil)
	cdc.RegisterConcrete(&MsgOpenSVMWindow{}, "pqc/MsgOpenSVMWindow", nil)
	cdc.RegisterConcrete(&MsgCloseSVMWindow{}, "pqc/MsgCloseSVMWindow", nil)
	cdc.RegisterConcrete(&MsgAuthorizeEVMDelegation{}, "pqc/MsgAuthorizeEVMDelegation", nil)
	cdc.RegisterConcrete(&MsgClearEVMDelegation{}, "pqc/MsgClearEVMDelegation", nil)
	cdc.RegisterConcrete(&MsgRegisterKEMKey{}, "pqc/MsgRegisterKEMKey", nil)
	cdc.RegisterConcrete(&MsgRemoveKEMKey{}, "pqc/MsgRemoveKEMKey", nil)
	cdc.RegisterConcrete(&MsgRegisterPQCMultisig{}, "pqc/MsgRegisterPQCMultisig", nil)
	cdc.RegisterConcrete(&MsgUpdateEVMLimits{}, "pqc/MsgUpdateEVMLimits", nil)
	cdc.RegisterConcrete(&PQCHybridSignature{}, "pqc/PQCHybridSignature", nil)
	cdc.RegisterConcrete(&PQCMultisigSignature{}, "pqc/PQCMultisigSignature", nil)
}
