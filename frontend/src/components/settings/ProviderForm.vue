<template>
  <form class="provider-form" @submit.prevent="save">
    <h3>
      {{ isEdit ? t("vault.editProvider") : t("vault.addProvider") }}
    </h3>

    <div class="provider-form__grid">
      <p>
        <label for="provider-name">{{ t("vault.providerName") }}</label>
        <input
          id="provider-name"
          v-model="name"
          class="input input--block"
          type="text"
          :placeholder="t('vault.providerName')"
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
          {{ t(field.hintKey) }}
        </small>
      </p>
    </div>

    <p v-if="isEdit && provider?.hasSecret" class="provider-form__hint">
      {{ t("vault.testSavedHint") }}
    </p>

    <p>
      <label class="provider-form__check">
        <input v-model="crypt" type="checkbox" />
        {{ t("vault.cryptLabel") }}
      </label>
      <small class="provider-form__hint">{{ t("vault.cryptHelp") }}</small>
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
        {{ t("buttons.save") }}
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
import { computed, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import {
  SECRET_FIELD,
  vaultErrorMessage,
  type ProviderFields,
  type ProviderType,
  type VaultProvider,
} from "@/api/vault";
import { useVaultStore } from "@/stores/vault";

const props = defineProps<{ provider: VaultProvider | null }>();
const emit = defineEmits<{
  saved: [created: boolean];
  cancel: [];
}>();

const { t } = useI18n();
const vaultStore = useVaultStore();

const isEdit = computed(() => props.provider !== null);
const typeOptions: ProviderType[] = ["s3", "sftp", "webdav", "local"];
const s3Providers = ["AWS", "Backblaze", "Cloudflare", "MinIO", "Other"];

const name = ref(props.provider?.name ?? "");
const type = ref<ProviderType>(props.provider?.type ?? "s3");
const crypt = ref(props.provider?.crypt ?? true); // padrão: ligado
const enabled = ref(props.provider?.enabled ?? true);
const saving = ref(false);
const testing = ref(false);
const error = ref("");
const testResult = ref<{ ok: boolean; message: string } | null>(null);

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
});

interface FieldDef {
  key: string;
  labelKey: string;
  inputType: string;
  secret?: boolean;
  hintKey?: string;
}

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
};

const fieldsForType = computed(() => FIELD_DEFS[type.value]);

const placeholderFor = (field: FieldDef): string => {
  if (field.secret && isEdit.value && props.provider?.hasSecret) {
    return t("vault.keepCurrentSecret");
  }
  return "";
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
  };
  const keys = [...base[type.value]];
  if (secret && !isEdit.value) keys.push(secret);
  return keys;
};

const validate = (requireName = true): boolean => {
  error.value = "";
  if (requireName && name.value.trim() === "") {
    error.value = t("vault.fieldRequired", { field: t("vault.providerName") });
    return false;
  }
  for (const key of requiredKeys()) {
    if ((values[key] ?? "").trim() === "") {
      const def = fieldsForType.value.find((f) => f.key === key);
      error.value = t("vault.fieldRequired", {
        field: def ? t(def.labelKey) : key,
      });
      return false;
    }
  }
  return true;
};

const buildFields = (): ProviderFields => {
  const fields: ProviderFields = {};
  for (const def of fieldsForType.value) {
    const raw = (values[def.key] ?? "").trim();
    if (raw === "") continue; // vazio: opcional ou "manter segredo atual"
    fields[def.key] = def.key === "port" ? Number(raw) : raw;
  }
  return fields;
};

const test = async () => {
  if (!validate(false)) return;
  testResult.value = null;
  testing.value = true;
  try {
    const secret = SECRET_FIELD[type.value];
    const secretEmpty = !secret || (values[secret] ?? "").trim() === "";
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
        name: name.value.trim(),
        crypt: crypt.value,
        enabled: enabled.value,
        fields: buildFields(),
      });
      emit("saved", false);
    } else {
      await vaultStore.addProvider({
        name: name.value.trim(),
        type: type.value,
        crypt: crypt.value,
        fields: buildFields(),
      });
      emit("saved", true);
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
