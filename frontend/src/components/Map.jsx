import React, { useEffect, useRef, useState, forwardRef, useImperativeHandle } from 'react';
import L from 'leaflet';
import * as h3 from 'h3-js';

import { MapPin, Info, RefreshCw, Crosshair, X } from 'lucide-react';
import LoadingPopup from './LoadingPopup';
import { getIpApproxLocation, getBrowserExactLocation, getGeolocationPermissionState } from '../utils/locationUtils';

const getReliableUserLocation = async (onSuccess, onApprox, onError) => {
  const perm = await getGeolocationPermissionState();

  // Only call browser geolocation automatically on page load if permission is already granted.
  // If not yet granted ('prompt') or 'denied', use IP approximate location without an unsolicited prompt.
  if (perm === 'granted') {
    try {
      const exact = await getBrowserExactLocation();
      if (onSuccess) onSuccess([exact.lat, exact.lng], exact);
      return;
    } catch {
      // Fall through to IP approximate location
    }
  }

  const ipLoc = await getIpApproxLocation();
  if (ipLoc) {
    if (onApprox) onApprox(ipLoc);
    else if (onSuccess) onSuccess([ipLoc.lat, ipLoc.lng], ipLoc);
  } else if (onError) {
    onError(new Error('Could not determine approximate location'));
  }
};

// Module-level in-memory cache that persists during SPA session and resets on hard page refresh
let memoryReviewsCache = {
  data: null,
  query: null
};

const AppMap = forwardRef(({ onReviewSelect, searchQuery, categoryQuery, mapUpdateTrigger, viewMode, currentUser, hexResolution }, ref) => {
  const mapRef = useRef(null);
  const mapInstance = useRef(null);
  const hexagonsLayer = useRef(null);
  const markersLayer = useRef(null);
  const userDotLayer = useRef(null);
  
  const [userLocation, setUserLocation] = useState(null);
  const [reviews, setReviews] = useState(() => memoryReviewsCache.data || []);
  const [loadingMsg, setLoadingMsg] = useState(null);
  
  const [selectedHexagon, setSelectedHexagon] = useState(null);
  const [hexSummary, setHexSummary] = useState(null);
  const [hexLoading, setHexLoading] = useState(false);

  const reviewsRef = useRef([]);
  const viewModeRef = useRef(viewMode);
  const userLocationRef = useRef(null);
  const userLocationMetaRef = useRef({ accuracy: 'accurate', city: '' });
  const showUserDotRef = useRef(false);
  const hexResolutionRef = useRef(hexResolution);

  useEffect(() => { reviewsRef.current = reviews; }, [reviews]);
  useEffect(() => { viewModeRef.current = viewMode; }, [viewMode]);
  useEffect(() => { userLocationRef.current = userLocation; }, [userLocation]);
  useEffect(() => { hexResolutionRef.current = hexResolution; updateLayout(); }, [hexResolution]);

  useEffect(() => {
    // 1. Initialize empty map
    if (!mapInstance.current) {
      mapInstance.current = L.map(mapRef.current, {
        zoomControl: false,
      });

      const cartoKey = import.meta.env.VITE_CARTO_API_KEY;
      const tileUrl = `https://{s}.basemaps.cartocdn.com/rastertiles/voyager/{z}/{x}/{y}{r}.png${cartoKey ? `?key=${cartoKey}` : ''}`;

      L.tileLayer(tileUrl, {
        attribution: '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors &copy; <a href="https://carto.com/attributions">CARTO</a>',
        subdomains: 'abcd',
        maxZoom: 20
      }).addTo(mapInstance.current);

      L.control.zoom({ position: 'bottomright' }).addTo(mapInstance.current);

      // Listen to zoom to update clusters
      mapInstance.current.on('zoomend', () => {
         updateLayout();
         saveMapState();
      });
      mapInstance.current.on('moveend', () => {
         updateLayout();
         saveMapState();
      });

      const saveMapState = () => {
         if (!mapInstance.current) return;
         const center = mapInstance.current.getCenter();
         const zoom = mapInstance.current.getZoom();
         sessionStorage.setItem('mapState', JSON.stringify({ lat: center.lat, lng: center.lng, zoom }));
      };
    }

    // 2. Restore map view state or request user geolocation
    const storedStateStr = sessionStorage.getItem('mapState');
    const storedUserLocStr = sessionStorage.getItem('userLoc');

    if (storedUserLocStr) {
      try {
        const parsedLoc = JSON.parse(storedUserLocStr);
        if (parsedLoc && Array.isArray(parsedLoc) && parsedLoc.length === 2 && (parsedLoc[0] !== 28.7041 || parsedLoc[1] !== 77.1025)) {
          setUserLocation(parsedLoc);
        } else {
          sessionStorage.removeItem('userLoc');
        }
      } catch (e) {}
    }

    if (storedStateStr) {
      try {
        const state = JSON.parse(storedStateStr);
        mapInstance.current.setView([state.lat, state.lng], state.zoom);
      } catch (e) {
        mapInstance.current.setView([20, 0], 2);
      }
    } else {
      // First visit: center on precise location if granted, otherwise automatically use IP approximate location
      getReliableUserLocation(
        (loc) => {
          setUserLocation(loc);
          userLocationMetaRef.current = { accuracy: 'accurate', city: '' };
          sessionStorage.setItem('userLoc', JSON.stringify(loc));
          if (mapInstance.current) {
            mapInstance.current.setView(loc, 13);
          }
        },
        (approxLoc) => {
          const coords = [approxLoc.lat, approxLoc.lng];
          setUserLocation(coords);
          userLocationMetaRef.current = { accuracy: 'approximate', city: approxLoc.city || '' };
          sessionStorage.setItem('userLoc', JSON.stringify(coords));
          if (mapInstance.current) {
            mapInstance.current.setView(coords, 11);
          }
        },
        () => {
          if (mapInstance.current) {
            mapInstance.current.setView([20, 0], 2);
          }
        }
      );
    }

    return () => {
      if (mapInstance.current) {
        mapInstance.current.off('zoomend');
        mapInstance.current.off('moveend');
      }
    };
  }, []);

  const updateReviewLikes = (reviewId, newLikes) => {
    setReviews(prevReviews => {
      const updated = prevReviews.map(r => {
        const id = r.id || r._id;
        if (id === reviewId || id?.toString() === reviewId?.toString()) {
          return { ...r, likes: newLikes };
        }
        return r;
      });
      if (memoryReviewsCache.data) {
        memoryReviewsCache.data = updated;
      }
      return updated;
    });
  };

  useImperativeHandle(ref, () => ({
    locateUser,
    updateReviewLikes,
    invalidateSize: () => {
      if (mapInstance.current) {
        mapInstance.current.invalidateSize();
      }
    },
    refetchReviews: () => initData(true)
  }));

  const locateUser = async () => {
    setLoadingMsg("Locating your position...");
    try {
      const exact = await getBrowserExactLocation();
      const loc = [exact.lat, exact.lng];
      setUserLocation(loc);
      userLocationMetaRef.current = { accuracy: 'accurate', city: '' };
      sessionStorage.setItem('userLoc', JSON.stringify(loc));
      sessionStorage.setItem('mapState', JSON.stringify({ lat: loc[0], lng: loc[1], zoom: 14 }));
      showUserDotRef.current = true;
      if (mapInstance.current) {
        mapInstance.current.flyTo(loc, 14);
        updateLayout();
      }
      setLoadingMsg(null);
      setTimeout(() => {
        showUserDotRef.current = false;
        updateLayout();
      }, 10000);
    } catch (error) {
      console.warn("Geolocation denied/unavailable, trying IP approximate location:", error);
      const ipLoc = await getIpApproxLocation();
      if (ipLoc) {
        const loc = [ipLoc.lat, ipLoc.lng];
        setUserLocation(loc);
        userLocationMetaRef.current = { accuracy: 'approximate', city: ipLoc.city || '' };
        sessionStorage.setItem('userLoc', JSON.stringify(loc));
        sessionStorage.setItem('mapState', JSON.stringify({ lat: loc[0], lng: loc[1], zoom: 11 }));
        showUserDotRef.current = true;
        if (mapInstance.current) {
          mapInstance.current.flyTo(loc, 11);
          updateLayout();
        }
        setLoadingMsg(`Approximate location via IP${ipLoc.city ? ` (${ipLoc.city})` : ''}`);
        setTimeout(() => setLoadingMsg(null), 2800);
        setTimeout(() => {
          showUserDotRef.current = false;
          updateLayout();
        }, 10000);
      } else {
        setLoadingMsg("Location access denied or unavailable.");
        setTimeout(() => setLoadingMsg(null), 3000);
      }
    }
  };

  const isInitialMount = useRef(true);

  useEffect(() => {
    if (isInitialMount.current) {
      isInitialMount.current = false;
      initData(false);
    } else {
      // If mapUpdateTrigger, searchQuery, or categoryQuery changed, fetch fresh data
      initData(true);
    }
  }, [searchQuery, categoryQuery, mapUpdateTrigger]);

  const initData = async (forced = false) => {
    const currentKey = `${searchQuery || ''}__${categoryQuery || 'All'}`;
    // If we have cached reviews for this exact search/category query and not forced, use memory instantly
    if (!forced && memoryReviewsCache.data && memoryReviewsCache.query === currentKey) {
      setReviews(memoryReviewsCache.data);
      setLoadingMsg(null);
      return;
    }

    try {
      if (!memoryReviewsCache.data) {
        setLoadingMsg("Fetching reviews...");
      }
      const API_URL = import.meta.env.VITE_API_URL || '';
      const params = new URLSearchParams();
      if (searchQuery && searchQuery.trim()) params.append('search', searchQuery.trim());
      if (categoryQuery && categoryQuery !== 'All') params.append('category', categoryQuery);
      const qStr = params.toString();
      const url = `${API_URL}/api/reviews${qStr ? `?${qStr}` : ''}`;
      const res = await fetch(url);
      const data = await res.json();
      
      let reviewList = Array.isArray(data) ? data : [];

      // Client-side safety filter to guarantee matching even with mixed data
      if (categoryQuery && categoryQuery !== 'All') {
        const catLower = categoryQuery.toLowerCase();
        const catWords = catLower.split(/[\s,&]+/).filter(w => w.length > 2);
        reviewList = reviewList.filter(r => {
          const rCat = (r.product?.category || r.category || '').toLowerCase();
          if (!rCat) return false;
          if (rCat === catLower || rCat.includes(catLower) || catLower.includes(rCat)) return true;
          return catWords.some(w => rCat.includes(w));
        });
      }

      memoryReviewsCache = {
        data: reviewList,
        query: currentKey
      };

      setReviews(reviewList);
      setLoadingMsg(null);
    } catch (error) {
      console.error("Fetch error:", error);
      if (!memoryReviewsCache.data) {
        setLoadingMsg("Error loading reviews.");
      }
    }
  };

  const fetchHexagonSummary = async (hexReviews) => {
      setHexLoading(true);
      setHexSummary(null);
      try {
          const API_URL = import.meta.env.VITE_API_URL || 'https://reviewpedia.onrender.com';
          const res = await fetch(`${API_URL}/api/agents/hexagon-summary`, {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ reviews: hexReviews.map(r => ({ rating: r.review?.rating, text: r.review?.text || r.review?.title })) })
          });
          const data = await res.json();
          if (data.success) setHexSummary(data.result);
          else setHexSummary("Failed to generate AI summary.");
      } catch (err) {
          setHexSummary("Network error generating summary.");
      } finally {
          setHexLoading(false);
      }
  };

  useEffect(() => {
    if (reviews.length >= 0 && mapInstance.current) {
      updateLayout();
    }
  }, [reviews, viewMode]);

  const updateLayout = () => {
    if (!mapInstance.current) return;

    if (hexagonsLayer.current) {
      mapInstance.current.removeLayer(hexagonsLayer.current);
    }
    if (markersLayer.current) {
      mapInstance.current.removeLayer(markersLayer.current);
    }
    if (userDotLayer.current) {
      mapInstance.current.removeLayer(userDotLayer.current);
    }

    hexagonsLayer.current = L.featureGroup().addTo(mapInstance.current);
    markersLayer.current = L.featureGroup().addTo(mapInstance.current);
    userDotLayer.current = L.featureGroup().addTo(mapInstance.current);

    // Plot User Location Dot
    if (showUserDotRef.current && userLocationRef.current) {
        const isApprox = userLocationMetaRef.current?.accuracy === 'approximate';
        const cityLabel = userLocationMetaRef.current?.city;
        const tooltipText = isApprox
          ? `Approximate location${cityLabel ? ` (${cityLabel})` : ''} via IP`
          : "You are here";
        const userIcon = L.divIcon({
            className: 'user-dot-marker',
            html: isApprox
              ? `<div style="background-color: rgba(14, 165, 233, 0.35); width: 28px; height: 28px; border-radius: 50%; border: 2px dashed #0ea5e9; display: flex; align-items: center; justify-content: center;"><div style="background-color: #0ea5e9; width: 10px; height: 10px; border-radius: 50%; border: 1px solid white;"></div></div>`
              : `<div style="background-color: var(--primary); width: 16px; height: 16px; border-radius: 50%; border: 1px solid white; box-shadow: 0 0 10px rgba(81, 56, 214, 0.5);"></div>`,
            iconSize: isApprox ? [28, 28] : [16, 16],
            iconAnchor: isApprox ? [14, 14] : [8, 8]
        });
        const userMarker = L.marker(userLocationRef.current, { icon: userIcon, zIndexOffset: 1000 }).bindTooltip(tooltipText);
        userDotLayer.current.addLayer(userMarker);
    }

    const currentReviews = reviewsRef.current;
    if (currentReviews.length === 0) return;

    const zoom = mapInstance.current.getZoom();
    const currentViewMode = viewModeRef.current;

    // Consumer Mode: Standard Markers Grouped by Location
    if (currentViewMode === 'consumer') {
       const groups = {};
       currentReviews.forEach(r => {
         const idx = r.location?.h3Index;
         if (!idx) return;
         if (!groups[idx]) {
           groups[idx] = [];
         }
         groups[idx].push(r);
       });
       
       Object.values(groups).forEach(cluster => {
           const centerLat = cluster[0].location?.lat;
           const centerLng = cluster[0].location?.lng;
           if (!centerLat || !centerLng) return;

           const bgColor = 'var(--primary)'; // Standardized indigo
           const size = cluster.length > 9 ? 26 : 22;
           const icon = L.divIcon({
              className: 'custom-marker',
              html: `<div style="background-color: ${bgColor}; width: ${size}px; height: ${size}px; border-radius: 50%; border: 1px solid white; display: flex; align-items: center; justify-content: center; color: white; font-weight: bold; font-size: ${cluster.length > 9 ? 10 : 11}px">${cluster.length}</div>`,
              iconSize: [size, size],
              iconAnchor: [size/2, size/2]
           });
           const marker = L.marker([centerLat, centerLng], { icon });
           marker.on('click', () => onReviewSelect(cluster)); // Pass array of reviews to App for UI
           markersLayer.current.addLayer(marker);
       });
       return; // Skip H3 logic entirely
    }
    
    // Business Mode: H3 Hexagonal Density
    if (currentViewMode === 'business') {
        let resolution = hexResolutionRef.current;

        const h3Counts = {};

        currentReviews.forEach(review => {
            // Force dynamic recalculation of h3Index based on the slider instead of the static database index
            const h3Index = h3.latLngToCell(review.location.lat, review.location.lng, resolution);
            h3Counts[h3Index] = (h3Counts[h3Index] || 0) + 1;
        });

        const maxCount = Math.max(...Object.values(h3Counts), 1);

        // We removed the marker fallback so the resolution slider is strictly honored at all zoom levels.

        Object.keys(h3Counts).forEach(h3Index => {
            const count = h3Counts[h3Index];
            const intensity = count / maxCount;

            const boundary = h3.cellToBoundary(h3Index);
            
            const polygon = L.polygon(boundary, {
                color: '#5138d6', // distinction color for business mode
                weight: 1,
                fillColor: `rgba(81, 56, 214, ${0.2 + (0.6 * intensity)})`,
                fillOpacity: 0.6 + (0.3 * intensity)
            });

            polygon.bindTooltip(`Density: ${count} Reviews`);
            polygon.on('click', () => {
                const hexReviews = currentReviews.filter(r => h3.latLngToCell(r.location.lat, r.location.lng, resolution) === h3Index);
                
                const ratings = hexReviews.map(r => r.review?.rating || 0).filter(r => r > 0);
                const avgRating = ratings.length > 0 ? (ratings.reduce((a,b)=>a+b,0)/ratings.length).toFixed(1) : 'N/A';
                const maxRating = ratings.length > 0 ? Math.max(...ratings) : 'N/A';
                const minRating = ratings.length > 0 ? Math.min(...ratings) : 'N/A';

                setSelectedHexagon({
                    id: h3Index,
                    count,
                    avgRating,
                    maxRating,
                    minRating
                });
                
                mapInstance.current.flyTo(polygon.getBounds().getCenter(), zoom + 1);
                fetchHexagonSummary(hexReviews);
            });

            hexagonsLayer.current.addLayer(polygon);
        });
    }
  };

  return (
    <div style={{ position: 'relative', width: '100%', height: '100%' }}>
      <LoadingPopup message={loadingMsg} />
      


      {/* Hexagon Side Panel */}
      {viewMode === 'business' && selectedHexagon && (
        <div className="glass-panel" style={{
            position: 'absolute', top: 100, right: 30, width: '380px', zIndex: 1000, 
            background: 'var(--surface-lowest)', borderRadius: '16px', border: '1px solid var(--outline-variant)',
            boxShadow: '0 4px 20px rgba(0,0,0,0.15)', padding: '24px', display: 'flex', flexDirection: 'column', gap: '20px',
            maxHeight: '80vh', overflowY: 'auto'
        }}>
            <button onClick={() => setSelectedHexagon(null)} style={{ position: 'absolute', top: 15, right: 15, background: 'none', border: 'none', cursor: 'pointer', color: 'var(--on-surface-variant)' }}>
                <X size={20} />
            </button>
            <h3 style={{ margin: 0, fontSize: '1.2rem', color: 'var(--on-surface)' }}>Hexagon Cluster</h3>
            <p style={{ margin: 0, fontSize: '0.85rem', color: 'var(--on-surface-variant)' }}>Region ID: {selectedHexagon.id}</p>
            
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                <div className="tonal-panel" style={{ padding: '12px', background: 'var(--surface-highest)' }}>
                    <div style={{ fontSize: '0.75rem', color: 'var(--on-surface-variant)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>Reviews</div>
                    <div style={{ fontSize: '1.5rem', fontWeight: 'bold', color: 'var(--primary)' }}>{selectedHexagon.count}</div>
                </div>
                <div className="tonal-panel" style={{ padding: '12px', background: 'var(--surface-highest)' }}>
                    <div style={{ fontSize: '0.75rem', color: 'var(--on-surface-variant)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>Avg Rating</div>
                    <div style={{ fontSize: '1.5rem', fontWeight: 'bold', color: 'var(--golden-star)' }}>{selectedHexagon.avgRating} <span style={{fontSize:'1rem'}}>★</span></div>
                </div>
                <div className="tonal-panel" style={{ padding: '12px', background: 'var(--surface-highest)' }}>
                    <div style={{ fontSize: '0.75rem', color: 'var(--on-surface-variant)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>Worst Rating</div>
                    <div style={{ fontSize: '1.2rem', fontWeight: 'bold', color: '#ef4444' }}>{selectedHexagon.minRating} <span style={{fontSize:'0.8rem'}}>★</span></div>
                </div>
                <div className="tonal-panel" style={{ padding: '12px', background: 'var(--surface-highest)' }}>
                    <div style={{ fontSize: '0.75rem', color: 'var(--on-surface-variant)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>Best Rating</div>
                    <div style={{ fontSize: '1.2rem', fontWeight: 'bold', color: '#22c55e' }}>{selectedHexagon.maxRating} <span style={{fontSize:'0.8rem'}}>★</span></div>
                </div>
            </div>

            <div style={{ marginTop: '10px' }}>
                <h4 style={{ margin: '0 0 10px 0', fontSize: '0.9rem', color: 'var(--on-surface)' }}>AI Sentimental Summary</h4>
                <div className="tonal-panel" style={{ padding: '16px', background: 'var(--surface-highest)', minHeight: '100px', fontSize: '0.9rem', lineHeight: '1.5', color: 'var(--on-surface)' }}>
                    {hexLoading ? (
                        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', color: 'var(--primary)' }}>
                            <RefreshCw className="animate-spin" size={16} /> Analyzing local sentiment...
                        </div>
                    ) : (
                        hexSummary || "No summary available."
                    )}
                </div>
            </div>
        </div>
      )}
      <div ref={mapRef} style={{ width: '100%', height: '100%' }} />
    </div>
  );
});

export default AppMap;
