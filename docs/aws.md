# AWS credentials on Windows

English | [日本語](./aws.ja.md)

wincappy (both `cappy.exe` and the tray app `wincappy.exe`) uses AWS for Amazon Transcribe and for summaries with Amazon Bedrock. Credentials are read with the AWS SDK from the same places as the AWS CLI; no credentials go in `config.toml`.

**Which profile:** `AWS_PROFILE`, then `profile` in `[profiles.<name>.aws]`, then `AWS_DEFAULT_PROFILE`, then `default`.

**Which Region:** `region` in `[profiles.<name>.aws]`, then `AWS_REGION` / `AWS_DEFAULT_REGION`, then the profile's `region`.

The profile can use anything the AWS SDK supports in `%USERPROFILE%\.aws\config` and `%USERPROFILE%\.aws\credentials`: IAM Identity Center (SSO), access keys, assuming a role, `credential_process`. The environment variables `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_SESSION_TOKEN` work too.

## Install the AWS CLI

The AWS CLI is not needed by wincappy itself, but it is the easiest way to sign in and to make the files above. Use the installer from [Install the AWS CLI](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html), or winget:

```powershell
winget install --id Amazon.AWSCLI
```

Open a new terminal window afterwards so that `aws` is on the `PATH`.

> Run `aws` in Windows (PowerShell or Command Prompt), not in WSL. The files made in WSL are in the Linux home directory, where wincappy does not look.

## 1. IAM Identity Center (SSO) (recommended)

If your organization signs in to AWS with IAM Identity Center, make a profile once:

```powershell
aws configure sso
# SSO session name: my-sso
# SSO start URL: https://my-org.awsapps.com/start
# SSO region: ap-northeast-1
# (the browser opens; sign in, then choose the account and the role)
# Default client Region: ap-northeast-1
# Profile name: wincappy
```

Then sign in whenever the session has expired (typically every 8 to 12 hours):

```powershell
aws sso login --profile wincappy
```

Write the profile in the config:

```toml
[profiles.aws.aws]
profile = "wincappy"
region = "ap-northeast-1"
bucket = "my-wincappy-bucket"   # same Region
```

## 2. Access keys of an IAM user

Use access keys only when SSO is not possible: they do not expire and must be kept safe.

```powershell
aws configure --profile wincappy
# AWS Access Key ID: AKIA...
# AWS Secret Access Key: ...
# Default region name: ap-northeast-1
# Default output format: json
```

The keys are saved in `%USERPROFILE%\.aws\credentials`. Set `profile = "wincappy"` in the config as above.

## 3. Assume a role

To use a role in another account, add a profile that assumes it in `%USERPROFILE%\.aws\config`:

```ini
[profile wincappy]
role_arn = arn:aws:iam::123456789012:role/wincappy
source_profile = my-base-profile     # an SSO or access key profile
region = ap-northeast-1
```

## Prepare the account

### S3 bucket

Amazon Transcribe reads the audio from S3. Make the bucket in the Region you transcribe in:

```powershell
aws s3 mb s3://my-wincappy-bucket --region ap-northeast-1 --profile wincappy
```

The audio goes to `s3://<bucket>/wincappy/<session id>/` and is deleted after transcription (`delete_remote_after`). A lifecycle rule that deletes objects under `wincappy/` after a day is a good safety net.

### Bedrock model access

To summarize with Bedrock, enable the model in **Model access** of the Amazon Bedrock console, in the Region of the inference profile you use. `region` in `[profiles.<name>.summary]` is the inference profile scope (`global`, `jp`, `us`, `eu`, `au`, `apac`) or a Region name; with a Region name, Bedrock is called in that Region.

```toml
[profiles.aws.summary]
region = "jp"
```

### IAM permissions

The user or role needs a policy like this (replace the bucket name; narrow `Resource` for Bedrock if you want to allow only some models):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "Transcribe",
      "Effect": "Allow",
      "Action": [
        "transcribe:StartTranscriptionJob",
        "transcribe:GetTranscriptionJob",
        "transcribe:DeleteTranscriptionJob",
        "transcribe:ListTranscriptionJobs"
      ],
      "Resource": "*"
    },
    {
      "Sid": "Audio",
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::my-wincappy-bucket/wincappy/*"
    },
    {
      "Sid": "Bedrock",
      "Effect": "Allow",
      "Action": ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"],
      "Resource": "*"
    }
  ]
}
```

Leave out the statements for the service you do not use (for example only `Bedrock` when you transcribe with Google or Azure and summarize with Bedrock).

## Check

```powershell
aws sts get-caller-identity --profile wincappy   # the credentials work
cappy doctor --profile aws                       # wincappy's settings, Amazon Transcribe and the summary model
```

If the tray app was already running, quit it from its menu and start it again after changing environment variables.

## Troubleshooting

| Message or symptom | What to do |
| --- | --- |
| "Cannot load the AWS configuration" | Check the profile name in `config.toml` and `%USERPROFILE%\.aws\config`. If `AWS_PROFILE` is set, it is used instead of `profile` in `config.toml`. |
| "No AWS credentials", `token has expired`, `InvalidGrantException` | The SSO session has expired. Run `aws sso login --profile <profile>`. |
| `AccessDenied` / `not authorized to perform` | Check the IAM policy above. For S3, check that the bucket name is right and in the same Region. |
| Bedrock: `AccessDeniedException` about the model, or the model is not found | Enable the model in **Model access** and check `region` in `[summary]` (the inference profile scope must offer the model). |
| Works in the terminal but not in the tray app | The tray app keeps the environment it was started with. Quit it from the menu and start it again. |
| Behind a proxy | Set `HTTPS_PROXY` for your user (`[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`), then open a new terminal and restart the tray app. |
