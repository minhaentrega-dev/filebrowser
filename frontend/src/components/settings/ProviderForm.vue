<template>
  <form class="provider-form" @submit.prevent="save">
    <h3>
      {{
        sourceMode
          ? t("import.connectInline")
          : isEdit
            ? t("vault.editProvider")
            : t("vault.addProvider")
      }}
    </h3>
    <p v-if="sourceMode" class="provider-form__hint">
      {{ t("import.connectInlineHint") }}
    </p>

    <div class="provider-form__grid">
      <p>
        <label for="provider-name">{{ t("vault.providerName") }}</label>
        <input
          id="provider-name"
          v-model="name"
          class="input input--block"
          type="text"
          :placeholder="sourceMode ? suggestedName : t('vault.providerName')"
        />
      </p>
      <p>
        <label for="provider-type">{{ t("vault.providerType") }}</label>
        <select
          id="provider-type"
          v-model="type"
          class="input input--block"
          :disabled="isEdit"
        >
          <option v-for="option in typeOptions" :key="option" :value="option">
            {{ t(`vault.types.${option}`) }}
          </option>
        </select>
      </p>

      <p v-for="field in fieldsForType" :key="field.key">
        <label :for="`provider-field-${field.key}`">
          {{ t(field.labelKey) }}
        </label>
        <select
          v-if="field.key === 'provider'"
          :id="`provider-field-${field.key}`"
          v-model="values[field.key]"
          class="input input--block"
        >
          <option v-for="option in s3Providers" :key="option" :value="option">
            {{ option }}
          </option>
        </select>
        <textarea
          v-else-if="field.inputType === 'textarea'"
          :id="`provider-field-${field.key}`"
          v-model="values[field.key]"
          class="input input--block provider-form__textarea"
          rows="4"
          :placeholder="placeholderFor(field)"
          autocomplete="off"
          spellcheck="false"
        ></textarea>
        <input
          v-else
          :id="`provider-field-${field.key}`"
          v-model="values[field.key]"
          class="input input--block"
          :type="field.inputType"
          :placeholder="placeholderFor(field)"
          :autocomplete="field.secret ? 'new-password' : 'off'"
        />
        <small v-if="field.hintKey" class="provider-form__hint">
          {{ t(field.hintKey, hintParamsFor(field)) }}
        </small>
      </p>
    </div>

    <div v-if="isOAuthType && !isEdit" class="provider-form__oauth">
      <p class="provider-form__hint">{{ t("vault.oauthHelp") }}</p>
      <button
        class="button"
        type="button"
        :disabled="saving || testing || oauthBusy"
        @click="connectOAuth"
      >
        <i class="material-icons provider-form__oauth-icon">open_in_new</i>
        {{ oauthBusy ? t("vault.oauthConnecting") : t("vault.oauthConnect") }}
      </button>
      <p v-if="oauthOpened" class="provider-form__ok" role="status">
        {{ t("vault.oauthOpened") }}
        <a
          v-if="oauthUrl"
          :href="oauthUrl"
          target="_blank"
          rel="noopener noreferrer"
        >
          {{ t("vault.oauthOpenLink") }}
        </a>
      </p>
    </div>

    <p v-if="type === 'icloud'" class="provider-form__warning" role="note">
      <strong>{{ t("vault.icloudWarningTitle") }}</strong>
      {{ t("vault.icloudWarningBody") }}
    </p>

    <p v-if="isEdit && provider?.hasSecret" class="provider-form__hint">
      {{ t("vault.testSavedHint") }}
    </p>

    <!-- Origem de importação: crypt sempre desligado (a cifra é aplicada
         no destino, o cofre) — sem toggle pra não esconder os arquivos. -->
    <p v-if="!sourceMode">
      <label class="provider-form__check">
        <input v-model="crypt" type="checkbox" />
        {{ t("vault.cryptLabel") }}
      </label>
      <small class="provider-form__hint">{{
        t(isSourceType ? "vault.cryptHelpSource" : "vault.cryptHelp")
      }}</small>
    </p>

    <p v-if="sourceMode">
      <label class="provider-form__check">
        <input v-model="saveForReuse" type="checkbox" />
        {{ t("import.saveForReuse") }}
      </label>
      <small class="provider-form__hint">{{ t("import.temporaryHint") }}</small>
    </p>

    <p v-if="isEdit">
      <label class="provider-form__check">
        <input v-model="enabled" type="checkbox" />
        {{ t("vault.enabledLabel") }}
      </label>
    </p>

    <p v-if="error" class="provider-form__error" role="alert">{{ error }}</p>
    <p
      v-if="testResult"
      :class="testResult.ok ? 'provider-form__ok' : 'provider-form__error'"
      role="status"
    >
      {{ testResult.message }}
    </p>

    <div class="provider-form__actions">
      <button
        class="button"
        type="button"
        :disabled="saving || testing"
        @click="test"
      >
        {{ testing ? t("vault.testing") : t("vault.test") }}
      </button>
      <button class="button" type="submit" :disabled="saving || testing">
        {{ sourceMode ? t("import.connect") : t("buttons.save") }}
      </button>
      <button
        class="button button--flat button--grey"
        type="button"
        :disabled="saving || testing"
        @click="emit('cancel')"
      >
        {{ t("buttons.cancel") }}
      </button>
    </div>
  </form>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  isOAuthProviderType,
  SECRET_FIELD,
  startOAuth,
  vaultErrorMessage,
  type OAuthProviderType,
  type ProviderFields,
  type ProviderType,
  type VaultProvider,
} from "@/api/vault";
import { useVaultStore } from "@/stores/vault";
import { baseURL } from "@/utils/constants";
import { buildProviderFields, textValue } from "@/utils/provider-fields";

// sourceMode: conectar origem inline na tela Importar. Crypt forçado
// desligado, checkbox "salvar pra reusar" desmarcado = conexão temporária
// (descartada ao fim da importação). Em settings (sem a prop) nada muda.
const props = withDefaults(
  defineProps<{ provider: VaultProvider | null; sourceMode?: boolean }>(),
  { sourceMode: false }
);
const emit = defineEmits<{
  saved: [created: boolean, provider?: VaultProvider];
  oauthStarted: [];
  cancel: [];
}>();

const { t } = useI18n();
const vaultStore = useVaultStore();

const isEdit = computed(() => props.provider !== null);
const typeOptions = computed<ProviderType[]>(() => {
  const options: ProviderType[] = [
    "s3",
    "sftp",
    "webdav",
    "local",
    "drive",
    "onedrive",
    "dropbox",
    "icloud",
  ];
  // storagebox (principal herdado) só aparece editando, não dá pra criar.
  if (props.provider && !options.includes(props.provider.type)) {
    options.unshift(props.provider.type);
  }
  return options;
});
const s3Providers = ["AWS", "Backblaze", "Cloudflare", "MinIO", "Other"];

const name = ref(props.provider?.name ?? "");
const type = ref<ProviderType>(props.provider?.type ?? "s3");
const crypt = ref(props.sourceMode ? false : (props.provider?.crypt ?? true)); // padrão: ligado (destino); origem: sempre desligado
const saveForReuse = ref(false); // desmarcado = temporária
const temporary = computed(() => props.sourceMode && !saveForReuse.value);
const enabled = ref(props.provider?.enabled ?? true);
const saving = ref(false);
const testing = ref(false);
const oauthBusy = ref(false);
const oauthOpened = ref(false);
const oauthUrl = ref("");
const error = ref("");
const testResult = ref<{ ok: boolean; message: string } | null>(null);

const isOAuthType = computed(() => isOAuthProviderType(type.value));
// Origens de importação (OAuth/iCloud): crypt desligado por padrão, senão
// os arquivos que já existem lá ficam escondidos atrás da cifra. A cifra
// da importação é aplicada no destino (cofre), não na origem.
const isSourceType = computed(
  () => isOAuthType.value || type.value === "icloud"
);

// Nome padrão sugerido da origem (placeholder; usado se ficar vazio).
const SOURCE_NAMES: Record<ProviderType, string> = {
  s3: "S3",
  sftp: "SFTP / Storage Box",
  webdav: "WebDAV",
  local: "Pasta local",
  storagebox: "Storage Box",
  drive: "Google Drive",
  onedrive: "OneDrive",
  dropbox: "Dropbox",
  icloud: "iCloud",
};
const suggestedName = computed(() =>
  t("import.sourceNameSuggestion", { type: SOURCE_NAMES[type.value] })
);
const effectiveName = (): string =>
  textValue(name.value) ||
  (props.sourceMode ? suggestedName.value : textValue(name.value));

watch(type, () => {
  if (props.sourceMode) crypt.value = false;
  else if (!isEdit.value) crypt.value = !isSourceType.value;
  oauthOpened.value = false;
  oauthUrl.value = "";
  testResult.value = null;
});

// Valores como texto no formulário; porta vira número ao enviar e o
// segredo nunca vem do servidor (começa vazio; vazio = manter atual).
const values = reactive<Record<string, string>>({
  provider: String(props.provider?.fields.provider ?? "AWS"),
  endpoint: String(props.provider?.fields.endpoint ?? ""),
  region: String(props.provider?.fields.region ?? ""),
  bucket: String(props.provider?.fields.bucket ?? ""),
  accessKeyId: String(props.provider?.fields.accessKeyId ?? ""),
  secretAccessKey: "",
  host: String(props.provider?.fields.host ?? ""),
  port: String(props.provider?.fields.port ?? "22"),
  user: String(props.provider?.fields.user ?? ""),
  password: "",
  url: String(props.provider?.fields.url ?? ""),
  path: String(props.provider?.fields.path ?? ""),
  clientId: String(props.provider?.fields.clientId ?? ""),
  clientSecret: "",
  token: "",
  appleId: String(props.provider?.fields.appleId ?? ""),
  trustToken: "",
});

interface FieldDef {
  key: string;
  labelKey: string;
  inputType: string; // "text" | "password" | "number" | "textarea"
  secret?: boolean;
  hintKey?: string;
}

// Drive/OneDrive/Dropbox têm os mesmos campos; muda só o console onde se
// cria o client_id/secret (hint) e o comando do rclone authorize.
const oauthFieldDefs = (oauthType: OAuthProviderType): FieldDef[] => [
  {
    key: "clientId",
    labelKey: "vault.fields.clientId",
    inputType: "text",
    hintKey: `vault.fieldHints.oauthClient.${oauthType}`,
  },
  {
    key: "clientSecret",
    labelKey: "vault.fields.clientSecret",
    inputType: "password",
    secret: true,
  },
  {
    key: "token",
    labelKey: "vault.fields.token",
    inputType: "textarea",
    secret: true,
    hintKey: "vault.fieldHints.token",
  },
];

const FIELD_DEFS: Record<ProviderType, FieldDef[]> = {
  s3: [
    { key: "provider", labelKey: "vault.fields.provider", inputType: "text" },
    {
      key: "endpoint",
      labelKey: "vault.fields.endpoint",
      inputType: "text",
      hintKey: "vault.fieldHints.endpoint",
    },
    {
      key: "region",
      labelKey: "vault.fields.region",
      inputType: "text",
      hintKey: "vault.fieldHints.region",
    },
    { key: "bucket", labelKey: "vault.fields.bucket", inputType: "text" },
    {
      key: "accessKeyId",
      labelKey: "vault.fields.accessKeyId",
      inputType: "text",
    },
    {
      key: "secretAccessKey",
      labelKey: "vault.fields.secretAccessKey",
      inputType: "password",
      secret: true,
    },
  ],
  sftp: [
    { key: "host", labelKey: "vault.fields.host", inputType: "text" },
    { key: "port", labelKey: "vault.fields.port", inputType: "number" },
    { key: "user", labelKey: "vault.fields.user", inputType: "text" },
    {
      key: "password",
      labelKey: "vault.fields.password",
      inputType: "password",
      secret: true,
    },
    {
      key: "path",
      labelKey: "vault.fields.path",
      inputType: "text",
      hintKey: "vault.fieldHints.path",
    },
  ],
  webdav: [
    {
      key: "url",
      labelKey: "vault.fields.url",
      inputType: "text",
      hintKey: "vault.fieldHints.url",
    },
    { key: "user", labelKey: "vault.fields.user", inputType: "text" },
    {
      key: "password",
      labelKey: "vault.fields.password",
      inputType: "password",
      secret: true,
    },
    {
      key: "path",
      labelKey: "vault.fields.path",
      inputType: "text",
      hintKey: "vault.fieldHints.path",
    },
  ],
  local: [
    {
      key: "path",
      labelKey: "vault.fields.localPath",
      inputType: "text",
      hintKey: "vault.fieldHints.localPath",
    },
  ],
  storagebox: [],
  drive: oauthFieldDefs("drive"),
  onedrive: oauthFieldDefs("onedrive"),
  dropbox: oauthFieldDefs("dropbox"),
  icloud: [
    {
      key: "appleId",
      labelKey: "vault.fields.appleId",
      inputType: "text",
      hintKey: "vault.fieldHints.appleId",
    },
    {
      key: "password",
      labelKey: "vault.fields.appPassword",
      inputType: "password",
      secret: true,
      hintKey: "vault.fieldHints.appPassword",
    },
    {
      key: "trustToken",
      labelKey: "vault.fields.trustToken",
      inputType: "password",
      secret: true,
      hintKey: "vault.fieldHints.trustToken",
    },
  ],
};

const fieldsForType = computed(() => FIELD_DEFS[type.value]);

const placeholderFor = (field: FieldDef): string => {
  if (field.secret && isEdit.value && props.provider?.hasSecret) {
    return t("vault.keepCurrentSecret");
  }
  return "";
};

// Parâmetros dos hints: comando certo do rclone authorize por tipo e a
// redirect URI exata pra cadastrar no console do provedor.
const hintParamsFor = (field: FieldDef): Record<string, string> => {
  if (field.key === "token") {
    return { command: `rclone authorize "${type.value}"` };
  }
  if (field.key === "clientId") {
    // Mesma URI que o servidor manda pro provedor (origem + BaseURL).
    const base = baseURL.replace(/\/+$/, "");
    return {
      redirectUri: `${window.location.origin}${base}/api/vault/oauth/callback`,
    };
  }
  return {};
};

// Campos obrigatórios por tipo. Segredo só é obrigatório ao criar;
// endpoint S3 é obrigatório fora da AWS.
const requiredKeys = (): string[] => {
  const secret = SECRET_FIELD[type.value];
  const base: Record<ProviderType, string[]> = {
    s3:
      values.provider === "AWS"
        ? ["bucket", "accessKeyId"]
        : ["endpoint", "bucket", "accessKeyId"],
    sftp: ["host", "user"],
    webdav: ["url", "user"],
    local: ["path"],
    storagebox: [],
    // Salvar manual exige o token (segredo, abaixo); clientId/clientSecret
    // só são obrigatórios no fluxo OAuth (botão conectar).
    drive: [],
    onedrive: [],
    dropbox: [],
    icloud: ["appleId"],
  };
  const keys = [...base[type.value]];
  if (secret && !isEdit.value) keys.push(secret);
  return keys;
};

const validate = (requireName = true): boolean => {
  error.value = "";
  if (requireName && effectiveName() === "") {
    error.value = t("vault.fieldRequired", { field: t("vault.providerName") });
    return false;
  }
  for (const key of requiredKeys()) {
    if (textValue(values[key]) === "") {
      const def = fieldsForType.value.find((f) => f.key === key);
      error.value = t("vault.fieldRequired", {
        field: def ? t(def.labelKey) : key,
      });
      return false;
    }
  }
  // clientId e clientSecret andam juntos: um sem o outro não conecta.
  if (isOAuthType.value) {
    const hasId = textValue(values.clientId) !== "";
    const hasSecret = textValue(values.clientSecret) !== "";
    if (hasId !== hasSecret) {
      error.value = t("vault.fieldRequired", {
        field: t(hasId ? "vault.fields.clientSecret" : "vault.fields.clientId"),
      });
      return false;
    }
  }
  return true;
};

// Fluxo OAuth: o servidor devolve a URL de autorização; abrimos em nova
// aba e o callback cria o provedor sozinho. Token não é necessário aqui.
const connectOAuth = async () => {
  error.value = "";
  testResult.value = null;
  oauthOpened.value = false;
  if (effectiveName() === "") {
    error.value = t("vault.fieldRequired", { field: t("vault.providerName") });
    return;
  }
  for (const key of ["clientId", "clientSecret"]) {
    if (textValue(values[key]) === "") {
      error.value = t("vault.fieldRequired", {
        field: t(`vault.fields.${key}`),
      });
      return;
    }
  }
  // Abre a aba já no clique (senão o navegador bloqueia como popup) e
  // navega quando a URL chegar.
  const popup = window.open("", "_blank");
  oauthBusy.value = true;
  try {
    const { url } = await vaultStore.withKey(() =>
      startOAuth(
        type.value as OAuthProviderType,
        effectiveName(),
        textValue(values.clientId),
        textValue(values.clientSecret),
        temporary.value
      )
    );
    if (props.sourceMode) {
      // O callback volta pra /import?connected=1: guarda o nome pra tela
      // selecionar exatamente a origem recém-conectada.
      try {
        sessionStorage.setItem("import-pending-source", effectiveName());
      } catch {
        /* sem storage: a tela cai pra última origem da lista */
      }
      emit("oauthStarted");
    }
    oauthUrl.value = url;
    if (popup) {
      popup.opener = null;
      popup.location.href = url;
    }
    oauthOpened.value = true;
  } catch (err) {
    popup?.close();
    error.value = t("vault.oauthFailed", { error: vaultErrorMessage(err) });
  } finally {
    oauthBusy.value = false;
  }
};

// Normaliza via util: porta (type="number") chega como number no
// v-model e .trim() direto quebrava salvar/testar SFTP.
const buildFields = (): ProviderFields =>
  buildProviderFields(fieldsForType.value, values);

const test = async () => {
  if (!validate(false)) return;
  testResult.value = null;
  testing.value = true;
  try {
    const secret = SECRET_FIELD[type.value];
    const secretEmpty = !secret || textValue(values[secret]) === "";
    // Editando sem redigitar o segredo: testa a configuração salva ({id}).
    const result =
      isEdit.value && props.provider && secretEmpty
        ? await vaultStore.testProvider({ id: props.provider.id })
        : await vaultStore.testProvider({
            type: type.value,
            fields: buildFields(),
          });
    testResult.value = result.ok
      ? { ok: true, message: t("vault.testOk") }
      : {
          ok: false,
          message: t("vault.testFailed", { error: result.error ?? "" }),
        };
  } catch (err) {
    testResult.value = {
      ok: false,
      message: t("vault.testFailed", { error: vaultErrorMessage(err) }),
    };
  } finally {
    testing.value = false;
  }
};

const save = async () => {
  if (!validate()) return;
  saving.value = true;
  try {
    if (isEdit.value && props.provider) {
      await vaultStore.editProvider(props.provider.id, {
        name: effectiveName(),
        crypt: crypt.value,
        enabled: enabled.value,
        fields: buildFields(),
      });
      emit("saved", false);
    } else {
      const created = await vaultStore.addProvider({
        name: effectiveName(),
        type: type.value,
        crypt: props.sourceMode ? false : crypt.value,
        temporary: temporary.value,
        fields: buildFields(),
      });
      emit("saved", true, created);
    }
  } catch (err) {
    error.value = t("vault.providerSaveFailed", {
      error: vaultErrorMessage(err),
    });
  } finally {
    saving.value = false;
  }
};
</script>

<style scoped>
.provider-form {
  margin-top: 1em;
  padding-top: 1em;
  border-top: 1px solid var(--divider);
}

.provider-form__grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 0 1em;
}

.provider-form label {
  display: block;
  margin-bottom: 0.2em;
  font-size: 0.8em;
  font-weight: 500;
  color: var(--textPrimary);
}

.provider-form__check {
  display: flex !important;
  align-items: center;
  gap: 0.5em;
  font-size: 0.95em !important;
  color: var(--textSecondary) !important;
  cursor: pointer;
}

.provider-form__hint {
  display: block;
  margin-top: 0.25em;
  color: var(--textPrimary);
  line-height: 1.4;
}

.provider-form__textarea {
  resize: vertical;
  font-family: monospace;
  font-size: 0.85em;
  word-break: break-all;
}

.provider-form__oauth {
  margin: 0.5em 0 1em;
  padding: 0.85em 1em;
  border: 1px solid var(--borderPrimary);
  border-radius: 10px;
  background: var(--surfaceSecondary);
}

.provider-form__oauth .button {
  min-height: 2.5em;
  margin-top: 0.5em;
}

.provider-form__oauth-icon {
  vertical-align: middle;
  font-size: 1.15em;
}

.provider-form__warning {
  padding: 0.85em 1em;
  border: 1px solid #ff7a1a;
  border-radius: 10px;
  color: var(--textSecondary);
  line-height: 1.5;
}

.provider-form__error {
  color: var(--red);
}

.provider-form__ok {
  color: #2e9e5b;
}

.provider-form__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5em;
  margin-top: 1em;
}

.provider-form__actions .button {
  min-height: 2.5em;
}
</style>
