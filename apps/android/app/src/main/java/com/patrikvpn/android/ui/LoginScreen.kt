package com.patrikvpn.android.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedSecureTextField
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.ui.theme.LocalStatusColors

private val EMAIL = Regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$")

@Composable
fun LoginScreen(vm: MainViewModel) {
    var registering by rememberSaveable { mutableStateOf(false) }
    var email by rememberSaveable { mutableStateOf("") }
    // Secrets are kept out of saved instance state (plain remember, not rememberSaveable).
    val passwordState = remember { TextFieldState() }
    val confirmState = remember { TextFieldState() }
    val password = passwordState.text.toString()
    val confirm = confirmState.text.toString()
    var code by remember { mutableStateOf("") }
    var useRecovery by rememberSaveable { mutableStateOf(false) }
    val busy by vm.authBusy.collectAsStateWithLifecycle()
    val error by vm.authError.collectAsStateWithLifecycle()
    val mfa by vm.mfaRequired.collectAsStateWithLifecycle()
    val context = LocalContext.current
    val locale = currentLocale()

    LaunchedEffect(mfa) { if (!mfa) code = "" }

    val emailValid = EMAIL.matches(email.trim())
    val passwordValid = if (registering) password.length in 10..128 else password.isNotEmpty()
    val confirmValid = !registering || confirm == password
    val codeValid = !mfa || registering || code.trim().length >= 6
    val canSubmit = !busy && emailValid && passwordValid && confirmValid && codeValid

    fun submit() {
        if (!canSubmit) return
        if (registering) {
            vm.register(email, password, if (locale.language == "fa") "fa" else "en")
        } else {
            vm.login(email, password, code.takeIf { mfa }, useRecovery)
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .safeDrawingPadding()
            .imePadding()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 24.dp, vertical = 32.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Image(
            painter = painterResource(R.drawable.ic_shield),
            contentDescription = null,
            modifier = Modifier.size(56.dp),
            colorFilter = androidx.compose.ui.graphics.ColorFilter.tint(MaterialTheme.colorScheme.primary),
        )
        Text(stringResource(R.string.app_name), style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold)
        Text(
            stringResource(if (registering) R.string.register_subtitle else R.string.login_subtitle),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.height(4.dp))

        OutlinedTextField(
            value = email,
            onValueChange = { email = it },
            label = { Text(stringResource(R.string.email)) },
            singleLine = true,
            isError = email.isNotEmpty() && !emailValid,
            supportingText = if (email.isNotEmpty() && !emailValid) {
                { Text(stringResource(R.string.invalid_email)) }
            } else {
                null
            },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, imeAction = ImeAction.Next),
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedSecureTextField(
            state = passwordState,
            label = { Text(stringResource(R.string.password)) },
            supportingText = if (registering) {
                { Text(stringResource(R.string.password_hint)) }
            } else {
                null
            },
            isError = registering && password.isNotEmpty() && !passwordValid,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = if (registering || mfa) ImeAction.Next else ImeAction.Done),
            modifier = Modifier.fillMaxWidth(),
        )
        if (registering) {
            OutlinedSecureTextField(
                state = confirmState,
                label = { Text(stringResource(R.string.confirm_password)) },
                isError = confirm.isNotEmpty() && !confirmValid,
                supportingText = if (confirm.isNotEmpty() && !confirmValid) {
                    { Text(stringResource(R.string.passwords_differ)) }
                } else {
                    null
                },
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done),
                modifier = Modifier.fillMaxWidth(),
            )
        }
        if (mfa && !registering) {
            OutlinedTextField(
                value = code,
                onValueChange = { code = it.take(32) },
                label = { Text(stringResource(if (useRecovery) R.string.recovery_code else R.string.totp_code)) },
                singleLine = true,
                keyboardOptions = KeyboardOptions(
                    keyboardType = if (useRecovery) KeyboardType.Ascii else KeyboardType.NumberPassword,
                    imeAction = ImeAction.Done,
                ),
                modifier = Modifier.fillMaxWidth(),
            )
            TextButton(onClick = { useRecovery = !useRecovery }) {
                Text(stringResource(if (useRecovery) R.string.use_totp else R.string.use_recovery))
            }
        }

        error?.let {
            Text(
                Messages.error(context, it.code, it.message),
                color = LocalStatusColors.current.danger,
                style = MaterialTheme.typography.bodyMedium,
                textAlign = TextAlign.Center,
            )
        }

        Button(onClick = ::submit, enabled = canSubmit, modifier = Modifier.fillMaxWidth().height(52.dp)) {
            if (busy) {
                CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp)
            } else {
                Text(stringResource(if (registering) R.string.create_account else R.string.sign_in))
            }
        }
        TextButton(onClick = {
            registering = !registering
            confirmState.clearText()
            vm.clearAuthError()
        }) {
            Text(stringResource(if (registering) R.string.have_account else R.string.no_account))
        }
        if (!registering) {
            TextButton(onClick = { vm.forgotPassword(email) }, enabled = emailValid && !busy) {
                Text(stringResource(R.string.forgot_password))
            }
        }
        Text(
            stringResource(R.string.login_privacy_note),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
    }
}
