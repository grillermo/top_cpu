import React, { useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import {
  Alert,
  Autocomplete,
  Box,
  Chip,
  CircularProgress,
  Container,
  CssBaseline,
  Stack,
  TextField,
  ThemeProvider,
  Typography,
  createTheme,
} from '@mui/material';
import RefreshIcon from '@mui/icons-material/Refresh';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import { LineChart } from '@mui/x-charts/LineChart';
import './styles.css';

type ProcessRank = {
  processId: string;
  processName: string;
  avgCpu: number;
  peakCpu: number;
  samples: number;
  totalCpu: number;
};

type TimelinePoint = {
  timestamp: string;
  avgCpu: number;
};

type TimelineSeries = {
  processId: string;
  processName: string;
  points: TimelinePoint[];
};

const theme = createTheme({
  palette: {
    mode: 'light',
    primary: { main: '#1f6feb' },
    background: { default: '#f6f8fa' },
  },
  shape: { borderRadius: 6 },
  typography: {
    fontFamily:
      'Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif',
  },
});

function toInputValue(date: Date): string {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
  return local.toISOString().slice(0, 16);
}

function fromInputValue(value: string): Date {
  return new Date(value);
}

function shortProcessName(processName: string): string {
  if (processName.length <= 88) return processName;
  return `${processName.slice(0, 42)} ... ${processName.slice(-38)}`;
}

function App() {
  const now = useMemo(() => new Date(), []);
  const [start, setStart] = useState(toInputValue(new Date(now.getTime() - 7 * 24 * 60 * 60 * 1000)));
  const [end, setEnd] = useState(toInputValue(now));
  const [processes, setProcesses] = useState<ProcessRank[]>([]);
  const [selected, setSelected] = useState<ProcessRank[]>([]);
  const [series, setSeries] = useState<TimelineSeries[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);

  const rangeParams = useMemo(() => {
    const params = new URLSearchParams();
    params.set('start', fromInputValue(start).toISOString());
    params.set('end', fromInputValue(end).toISOString());
    return params;
  }, [start, end]);

  useEffect(() => {
    let cancelled = false;
    async function loadProcesses() {
      const params = new URLSearchParams(rangeParams);
      params.set('limit', '100');
      const res = await fetch(`/api/processes?${params}`);
      if (!res.ok) throw new Error(await res.text());
      const data = await res.json();
      if (!cancelled) {
        setProcesses(data.processes ?? []);
      }
    }
    loadProcesses().catch((err) => {
      if (!cancelled) setError(err instanceof Error ? err.message : String(err));
    });
    return () => {
      cancelled = true;
    };
  }, [rangeParams, refreshKey]);

  useEffect(() => {
    let cancelled = false;
    async function loadTimeline() {
      setLoading(true);
      setError(null);
      const params = new URLSearchParams(rangeParams);
      params.set('limit', '10');
      params.set('buckets', '168');
      selected.forEach((p) => params.append('process_id', p.processId));
      const res = await fetch(`/api/timeline?${params}`);
      if (!res.ok) throw new Error(await res.text());
      const data = await res.json();
      if (!cancelled) {
        setSeries(data.series ?? []);
      }
    }
    loadTimeline()
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [rangeParams, selected, refreshKey]);

  const xAxis = useMemo(() => {
    const first = series[0]?.points ?? [];
    return first.map((point) => new Date(point.timestamp));
  }, [series]);

  const chartSeries = useMemo(
    () =>
      series.map((item) => ({
        id: item.processId,
        label: shortProcessName(item.processName),
        data: item.points.map((point) => point.avgCpu),
        curve: 'linear' as const,
        showMark: false,
      })),
    [series],
  );

  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <Container maxWidth="xl" className="page">
        <Stack spacing={2.5}>
          <Box className="header">
            <Box>
              <Typography variant="h4" component="h1" fontWeight={700}>
                top_cpu
              </Typography>
              <Typography color="text.secondary">
                Historical CPU by process name
              </Typography>
            </Box>
            <Tooltip title="Refresh">
              <IconButton onClick={() => setRefreshKey((n) => n + 1)} color="primary">
                <RefreshIcon />
              </IconButton>
            </Tooltip>
          </Box>

          <Box className="toolbar">
            <TextField
              label="Start"
              type="datetime-local"
              value={start}
              onChange={(event) => setStart(event.target.value)}
              InputLabelProps={{ shrink: true }}
              size="small"
            />
            <TextField
              label="End"
              type="datetime-local"
              value={end}
              onChange={(event) => setEnd(event.target.value)}
              InputLabelProps={{ shrink: true }}
              size="small"
            />
            <Autocomplete
              multiple
              className="process-picker"
              options={processes}
              value={selected}
              getOptionLabel={(option) => shortProcessName(option.processName)}
              isOptionEqualToValue={(option, value) => option.processId === value.processId}
              onChange={(_, value) => setSelected(value)}
              renderTags={(value, getTagProps) =>
                value.map((option, index) => (
                  <Chip
                    {...getTagProps({ index })}
                    key={option.processId}
                    label={shortProcessName(option.processName)}
                    title={option.processName}
                    size="small"
                  />
                ))
              }
              renderInput={(params) => (
                <TextField {...params} label="Processes" placeholder="Default: top 10" size="small" />
              )}
            />
          </Box>

          {error && <Alert severity="error">{error}</Alert>}

          <Box className="chart-shell">
            {loading ? (
              <Box className="center">
                <CircularProgress />
              </Box>
            ) : series.length === 0 ? (
              <Box className="center">
                <Typography color="text.secondary">No samples in this range yet.</Typography>
              </Box>
            ) : (
              <LineChart
                height={520}
                xAxis={[
                  {
                    data: xAxis,
                    scaleType: 'time',
                    valueFormatter: (value) =>
                      value instanceof Date ? value.toLocaleString() : String(value),
                  },
                ]}
                yAxis={[{ label: 'CPU %' }]}
                series={chartSeries}
                margin={{ left: 72, right: 32, top: 32, bottom: 72 }}
              />
            )}
          </Box>

          <Box className="rank-list">
            <Typography variant="h6">Ranked processes</Typography>
            {processes.slice(0, 10).map((p, index) => (
              <Box className="rank-row" key={p.processId}>
                <Typography className="rank-index">{index + 1}</Typography>
                <Typography className="rank-command" title={p.processName}>
                  {shortProcessName(p.processName)}
                </Typography>
                <Typography className="rank-metric">{p.avgCpu.toFixed(1)}% avg</Typography>
                <Typography className="rank-metric">{p.peakCpu.toFixed(1)}% peak</Typography>
              </Box>
            ))}
          </Box>
        </Stack>
      </Container>
    </ThemeProvider>
  );
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
