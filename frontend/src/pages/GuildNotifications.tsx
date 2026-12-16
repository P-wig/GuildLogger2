import { useEffect, useState } from "react";
import type { AxiosError } from "axios";
import { useParams, Link as RouterLink } from "react-router";
import Alert from "@mui/material/Alert";
import Box from "@mui/material/Box";
import Button from "@mui/material/Button";
import LoadingButton from "@mui/lab/LoadingButton";
import Card from "@mui/material/Card";
import CardContent from "@mui/material/CardContent";
import CircularProgress from "@mui/material/CircularProgress";
import FormControlLabel from "@mui/material/FormControlLabel";
import Stack from "@mui/material/Stack";
import Switch from "@mui/material/Switch";
import TextField from "@mui/material/TextField";
import Typography from "@mui/material/Typography";
import { guildsApi, type LinkedGuild } from "../api/guilds";

const MAX_YEAR = 50;
const MAX_YEARS = 20;
const DISCORD_ID = /^\d{17,20}$/;

type Settings = { enabled: boolean; channelId: string; years: number[] };

// Returns the sorted, de-duplicated years, or an error message when the text is not valid.
function parseYears(text: string): { years: number[] } | { error: string } {
  const parts = text.split(/[,\s]+/).filter(Boolean);
  const years = new Set<number>();
  for (const p of parts) {
    const n = Number(p);
    if (!Number.isInteger(n) || n < 1 || n > MAX_YEAR) {
      return { error: `Years must be whole numbers between 1 and ${MAX_YEAR}.` };
    }
    years.add(n);
  }
  if (years.size > MAX_YEARS) return { error: `Use at most ${MAX_YEARS} years.` };
  return { years: [...years].sort((a, b) => a - b) };
}

function errorMessage(err: unknown, fallback: string): string {
  return (err as AxiosError<{ error?: string }>).response?.data?.error ?? fallback;
}

export const GuildNotifications = () => {
  const { guildId } = useParams<{ guildId: string }>();

  const [guild, setGuild] = useState<LinkedGuild | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [saved, setSaved] = useState<Settings | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [channelId, setChannelId] = useState("");
  const [yearsText, setYearsText] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saveDone, setSaveDone] = useState(false);

  const [runningAnniv, setRunningAnniv] = useState(false);
  const [annivResult, setAnnivResult] = useState<{ severity: "success" | "info" | "error"; text: string } | null>(null);
  const [runningReminders, setRunningReminders] = useState(false);
  const [reminderResult, setReminderResult] = useState<{ severity: "success" | "info" | "error"; text: string } | null>(null);

  useEffect(() => {
    if (!guildId) return;
    guildsApi
      .getMyGuilds()
      .then((res) => {
        const found = (res.data.guilds ?? []).find((g) => g.guildId === guildId) ?? null;
        setGuild(found);
        const m = found?.notificationConfig?.milestoneNotifications;
        const initial: Settings = {
          enabled: m?.enabled ?? false,
          channelId: m?.notificationChannelId ?? "",
          years: [...(m?.anniversaryYears ?? [])].sort((a, b) => a - b),
        };
        setSaved(initial);
        setEnabled(initial.enabled);
        setChannelId(initial.channelId);
        setYearsText(initial.years.join(", "));
      })
      .catch((err) => setLoadError(errorMessage(err, "Failed to load guild. Check your connection or permissions.")))
      .finally(() => setLoading(false));
  }, [guildId]);

  const back = (
    <Button component={RouterLink} to={`/app/guilds/${guildId}`} size="small">
      ← Dashboard
    </Button>
  );

  if (loading) {
    return (
      <Box sx={{ display: "flex", justifyContent: "center", mt: 8 }}>
        <CircularProgress />
      </Box>
    );
  }

  if (loadError || !guild || !saved) {
    return (
      <Box sx={{ maxWidth: 600, mx: "auto", mt: 4 }}>
        <Alert severity="error">{loadError ?? "Guild not found."}</Alert>
        <Box sx={{ mt: 2 }}>{back}</Box>
      </Box>
    );
  }

  if (!guild.isOwner) {
    return (
      <Box sx={{ maxWidth: 600, mx: "auto", mt: 4 }}>
        <Alert severity="warning">Only the guild owner can manage notification settings.</Alert>
        <Box sx={{ mt: 2 }}>{back}</Box>
      </Box>
    );
  }

  const parsed = parseYears(yearsText);
  const trimmedChannel = channelId.trim();
  let validationError: string | null = null;
  if ("error" in parsed) {
    validationError = parsed.error;
  } else if (trimmedChannel !== "" && !DISCORD_ID.test(trimmedChannel)) {
    validationError = "Channel must be a Discord channel ID (17-20 digits).";
  } else if (enabled && trimmedChannel === "") {
    validationError = "Enter a channel ID to enable anniversary announcements.";
  } else if (enabled && parsed.years.length === 0) {
    validationError = "Enter at least one anniversary year to enable announcements.";
  }

  const years = "years" in parsed ? parsed.years : [];
  const dirty =
    enabled !== saved.enabled ||
    trimmedChannel !== saved.channelId ||
    years.join(",") !== saved.years.join(",") ||
    "error" in parsed;

  const handleSave = async () => {
    if (!guildId || validationError) return;
    setSaving(true);
    setSaveError(null);
    setSaveDone(false);
    try {
      await guildsApi.updateNotificationConfig(guildId, {
        enabled,
        notificationChannelId: trimmedChannel,
        anniversaryYears: years,
      });
      setSaved({ enabled, channelId: trimmedChannel, years });
      setYearsText(years.join(", "));
      setSaveDone(true);
    } catch (err) {
      setSaveError(errorMessage(err, "Failed to save notification settings."));
    } finally {
      setSaving(false);
    }
  };

  const handleRunAnniversaries = async () => {
    if (!guildId) return;
    setRunningAnniv(true);
    setAnnivResult(null);
    try {
      const { data } = await guildsApi.runAnniversaries(guildId);
      if (data.skipped) {
        setAnnivResult({ severity: "info", text: `Nothing sent: ${data.skipped}.` });
      } else {
        const failed = data.failed?.length ?? 0;
        setAnnivResult({
          severity: failed > 0 ? "error" : "success",
          text: `Announced ${data.notified} anniversar${data.notified === 1 ? "y" : "ies"}${failed > 0 ? `; ${failed} failed to send` : ""}.`,
        });
      }
    } catch (err) {
      setAnnivResult({ severity: "error", text: errorMessage(err, "Failed to run anniversary announcements.") });
    } finally {
      setRunningAnniv(false);
    }
  };

  const handleRunReminders = async () => {
    if (!guildId) return;
    setRunningReminders(true);
    setReminderResult(null);
    try {
      const { data } = await guildsApi.runReminders(guildId);
      const failed = data.failed?.length ?? 0;
      setReminderResult({
        severity: failed > 0 ? "error" : data.processed === 0 ? "info" : "success",
        text:
          data.processed === 0
            ? "No events needed a reminder right now."
            : `Sent ${data.reminded} reminder${data.reminded === 1 ? "" : "s"} for ${data.processed} event${data.processed === 1 ? "" : "s"}${failed > 0 ? `; ${failed} failed (will retry automatically)` : ""}.`,
      });
    } catch (err) {
      setReminderResult({ severity: "error", text: errorMessage(err, "Failed to run event reminders.") });
    } finally {
      setRunningReminders(false);
    }
  };

  return (
    <Box sx={{ maxWidth: 800, mx: "auto" }}>
      <Stack direction="row" alignItems="center" spacing={2} sx={{ mb: 3 }}>
        {back}
        <Typography variant="h5">Notifications</Typography>
        <Typography variant="body2" color="text.secondary">{guild.name}</Typography>
      </Stack>

      <Stack spacing={3}>
        <Card variant="outlined">
          <CardContent>
            <Typography variant="h6" gutterBottom>Anniversary announcements</Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
              When enabled, the bot checks hourly and posts a congratulation in the channel below for each member
              reaching one of the listed years since they joined the Discord server. Each guild posts at most once per
              UTC day, and members who opted out are skipped.
            </Typography>

            <Stack spacing={2}>
              <FormControlLabel
                control={<Switch checked={enabled} onChange={(e) => { setEnabled(e.target.checked); setSaveDone(false); }} />}
                label="Enable anniversary announcements"
              />
              <TextField
                label="Announcement channel ID"
                size="small"
                value={channelId}
                onChange={(e) => { setChannelId(e.target.value); setSaveDone(false); }}
                helperText="Right-click the channel in Discord (Developer Mode on) and choose Copy Channel ID."
                slotProps={{ htmlInput: { inputMode: "numeric" } }}
              />
              <TextField
                label="Anniversary years"
                size="small"
                value={yearsText}
                onChange={(e) => { setYearsText(e.target.value); setSaveDone(false); }}
                helperText="Comma-separated years, for example 1, 2, 5."
              />

              {validationError && <Alert severity="warning">{validationError}</Alert>}
              {saveError && <Alert severity="error">{saveError}</Alert>}
              {saveDone && !dirty && <Alert severity="success">Settings saved.</Alert>}

              <Box>
                <LoadingButton
                  variant="contained"
                  loading={saving}
                  disabled={!dirty || !!validationError}
                  onClick={handleSave}
                >
                  Save
                </LoadingButton>
              </Box>
            </Stack>
          </CardContent>
        </Card>

        <Card variant="outlined">
          <CardContent>
            <Typography variant="h6" gutterBottom>Event reminders</Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
              Members who answered "Maybe" automatically get a DM about an hour before the event starts. There is
              nothing to configure; use the button below to send any that are due right now.
            </Typography>
            {reminderResult && <Alert severity={reminderResult.severity} sx={{ mb: 2 }}>{reminderResult.text}</Alert>}
            <LoadingButton variant="outlined" loading={runningReminders} onClick={handleRunReminders}>
              Send due reminders now
            </LoadingButton>
          </CardContent>
        </Card>

        <Card variant="outlined">
          <CardContent>
            <Typography variant="h6" gutterBottom>Run anniversary announcements now</Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
              Runs the same check immediately using the saved settings. It still posts only once per UTC day, so it
              does nothing if today's announcements were already sent.
            </Typography>
            {dirty && <Alert severity="info" sx={{ mb: 2 }}>Save your changes first; this uses the saved settings.</Alert>}
            {annivResult && <Alert severity={annivResult.severity} sx={{ mb: 2 }}>{annivResult.text}</Alert>}
            <LoadingButton variant="outlined" loading={runningAnniv} disabled={dirty} onClick={handleRunAnniversaries}>
              Announce anniversaries now
            </LoadingButton>
          </CardContent>
        </Card>
      </Stack>
    </Box>
  );
};
