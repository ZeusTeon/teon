package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	cmted25519 "github.com/cometbft/cometbft/crypto/ed25519"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	"github.com/cometbft/cometbft/privval"

	"teon.network/validatorpolicy"
)

type validatorStatusData struct {
	Policy *validatorpolicy.State `json:"policy"`
	Height int64                  `json:"height"`
}

func validatorCommand(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	server := flags.String("server", "http://127.0.0.1:8080", "HTTPS or loopback TEON API root")
	keyFile := flags.String("key-file", "./data/cometbft/config/priv_validator_key.json", "local validator key; never sent to the API")
	requestFile := flags.String("request", "", "candidate request JSON")
	output := flags.String("output", "", "new output JSON file")
	var approvalFiles hostList
	flags.Var(&approvalFiles, "approval", "signed request JSON to merge; repeat for each validator")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	root, err := safeServerURL(*server)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: rejectRedirect}
	var status apiResponse[validatorStatusData]
	if err := getJSON(ctx, client, root+"/api/validators", &status); err != nil {
		return err
	}
	if !status.Success || status.Data.Policy == nil {
		return fmt.Errorf("node has no validator admission policy")
	}
	if err := status.Data.Policy.Validate(); err != nil {
		return err
	}
	if command == "validator-status" {
		data, _ := json.MarshalIndent(status.Data, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	policy := status.Data.Policy.Clone()
	height := status.Data.Height + 1
	policy.Advance(height)
	var admission validatorpolicy.Admission
	if command == "validator-request" {
		key, err := readValidatorKey(*keyFile)
		if err != nil {
			return err
		}
		admission = validatorpolicy.Admission{
			NetworkID: policy.NetworkID, Sequence: policy.Sequence + 1, ExpiresHeight: height + 10000,
			PublicKey: base64.StdEncoding.EncodeToString(key.PubKey().Bytes()), Power: validatorpolicy.AdmissionPower,
		}
		message, err := admission.SignBytes()
		if err != nil {
			return err
		}
		signature, err := key.Sign(append([]byte("candidate/"), message...))
		if err != nil {
			return err
		}
		admission.Proof = base64.StdEncoding.EncodeToString(signature)
	} else {
		if err := readAdmission(*requestFile, &admission); err != nil {
			return err
		}
	}
	if err := admission.ValidateProof(); err != nil {
		return err
	}
	if policy.Pending != nil || admission.NetworkID != policy.NetworkID || admission.Sequence != policy.Sequence+1 || admission.ExpiresHeight < height {
		return fmt.Errorf("request is stale or another admission is pending")
	}
	for _, validator := range policy.Validators {
		if validator.PublicKey == admission.PublicKey {
			return fmt.Errorf("candidate is already a validator")
		}
	}
	if command == "validator-approve" {
		key, err := readValidatorKey(*keyFile)
		if err != nil {
			return err
		}
		publicKey := base64.StdEncoding.EncodeToString(key.PubKey().Bytes())
		member := false
		for _, validator := range policy.Validators {
			member = member || validator.PublicKey == publicKey
		}
		if !member {
			return fmt.Errorf("local key is not a current validator")
		}
		for _, approval := range admission.Approvals {
			if approval.PublicKey == publicKey {
				return fmt.Errorf("this validator has already approved the request")
			}
		}
		message, _ := admission.SignBytes()
		signature, err := key.Sign(message)
		if err != nil {
			return err
		}
		admission.Approvals = append(admission.Approvals, validatorpolicy.Approval{PublicKey: publicKey, Signature: base64.StdEncoding.EncodeToString(signature)})
	}
	if command == "validator-request" || command == "validator-approve" {
		if *output == "" {
			return fmt.Errorf("--output is required")
		}
		if err := writeAdmission(*output, admission); err != nil {
			return err
		}
		fmt.Printf("Saved %s for network %s, candidate %s, admission sequence %d.\n", *output, admission.NetworkID, admission.PublicKey, admission.Sequence)
		return nil
	}
	if command != "validator-submit" {
		return fmt.Errorf("unknown validator command")
	}
	message, _ := admission.SignBytes()
	for _, path := range approvalFiles {
		var signed validatorpolicy.Admission
		if err := readAdmission(path, &signed); err != nil {
			return err
		}
		other, _ := signed.SignBytes()
		if !bytes.Equal(message, other) || signed.Proof != admission.Proof {
			return fmt.Errorf("approval belongs to a different request")
		}
		admission.Approvals = append(admission.Approvals, signed.Approvals...)
	}
	if err := policy.Apply(admission, height); err != nil {
		return err
	}
	body, err := json.Marshal(admission)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, root+"/api/validators/admissions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusAccepted {
		return fmt.Errorf("admission rejected: %s", string(data))
	}
	fmt.Printf("Admission submitted: %s\n", data)
	return nil
}

func readValidatorKey(path string) (cmted25519.PrivKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) > 16384 {
		return nil, fmt.Errorf("validator key file is too large")
	}
	var file privval.FilePVKey
	if err := cmtjson.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	key, ok := file.PrivKey.(cmted25519.PrivKey)
	if !ok || len(key) != 64 || file.PubKey == nil || !bytes.Equal(key.PubKey().Bytes(), file.PubKey.Bytes()) {
		return nil, fmt.Errorf("valid matching Ed25519 validator key required")
	}
	return key, nil
}

func readAdmission(path string, admission *validatorpolicy.Admission) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 65537))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(admission); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing admission data")
	}
	return admission.ValidateProof()
}

func writeAdmission(path string, admission validatorpolicy.Admission) error {
	data, err := json.MarshalIndent(admission, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	return file.Sync()
}
