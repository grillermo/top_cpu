import React, { useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import {
  Alert,
  Autocomplete,
  Box,
  Checkbox,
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
  service?: string;
  role?: string;
  avgCpu: number;
  peakCpu: number;
  samples: number;
  totalCpu: number;
};

type ServiceRank = {
  service: string;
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
  service?: string;
  role?: string;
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
  const [services, setServices] = useState<ServiceRank[]>([]);
  const [selectedService, setSelectedService] = useState<ServiceRank | null>(null);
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
    async function loadServices() {
      const params = new URLSearchParams(rangeParams);
      params.set('limit', '100');
      const res = await fetch(`/api/services?${params}`);
      if (!res.ok) throw new Error(await res.text());
      const data = await res.json();
      if (!cancelled) {
        setServices(data.services ?? []);
      }
    }
    loadServices().catch((err) => {
      if (!cancelled) setError(err instanceof Error ? err.message : String(err));
    });
    return () => {
      cancelled = true;
    };
  }, [rangeParams, refreshKey]);

  useEffect(() => {
    let cancelled = false;
    async function loadProcesses() {
      const params = new URLSearchParams(rangeParams);
      if (selectedService) params.set('service', selectedService.service);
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
  }, [rangeParams, refreshKey, selectedService]);

  useEffect(() => {
    let cancelled = false;
    async function loadTimeline() {
      setLoading(true);
      setError(null);
      const params = new URLSearchParams(rangeParams);
      params.set('buckets', '168');
      selected.forEach((p) => params.append('process_id', p.processId));
      if (selectedService) params.set('service', selectedService.service);
      const endpoint = selectedService || selected.length > 0 ? '/api/timeline' : '/api/service-timeline';
      const res = await fetch(`${endpoint}?${params}`);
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
  }, [rangeParams, selected, selectedService, refreshKey]);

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
                Historical CPU by service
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
              className="service-picker"
              options={services}
              value={selectedService}
              getOptionLabel={(option) => option.service}
              isOptionEqualToValue={(option, value) => option.service === value.service}
              onChange={(_, value) => {
                setSelectedService(value);
                setSelected([]);
              }}
              renderInput={(params) => <TextField {...params} label="Service" placeholder="All services" size="small" />}
            />
            <Autocomplete
              multiple
              disableCloseOnSelect
              limitTags={3}
              className="process-picker"
              options={processes}
              value={selected}
              getOptionLabel={(option) => shortProcessName(option.processName)}
              isOptionEqualToValue={(option, value) => option.processId === value.processId}
              onChange={(_, value) => setSelected(value)}
              renderOption={(props, option, { selected: optionSelected }) => {
                const { key, ...optionProps } = props;
                return (
                  <Box component="li" key={key} {...optionProps}>
                    <Checkbox checked={optionSelected} size="small" />
                    <Box className="process-option">
                      <Typography className="process-option-name" title={option.processName}>
                        {shortProcessName(option.processName)}
                      </Typography>
                      <Typography className="process-option-meta" color="text.secondary">
                        {option.avgCpu.toFixed(1)}% avg
                        {option.service ? ` / ${option.service}` : ''}
                      </Typography>
                    </Box>
                  </Box>
                );
              }}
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
                <TextField {...params} label="Processes" placeholder="Select processes for graph" size="small" />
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
            <Typography variant="h6">{selectedService ? `Processes in ${selectedService.service}` : 'Ranked services'}</Typography>
            {(selectedService ? processes : services).map((item, index) => (
              <Box className="rank-row" key={selectedService ? (item as ProcessRank).processId : (item as ServiceRank).service}>
                <Typography className="rank-index">{index + 1}</Typography>
                <Typography
                  className="rank-command"
                  title={selectedService ? (item as ProcessRank).processName : (item as ServiceRank).service}
                >
                  {shortProcessName(selectedService ? (item as ProcessRank).processName : (item as ServiceRank).service)}
                </Typography>
                <Typography className="rank-metric">{item.avgCpu.toFixed(1)}% avg</Typography>
                <Typography className="rank-metric">{item.peakCpu.toFixed(1)}% peak</Typography>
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
